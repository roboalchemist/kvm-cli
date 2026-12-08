package jetkvm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4"
)

const (
	// defaultConnectTimeout bounds login + signalling + data-channel setup.
	defaultConnectTimeout = 20 * time.Second
	// defaultPollInterval is the delay between /webrtc/events long polls.
	defaultPollInterval = 200 * time.Millisecond
	// rpcChannelLabel is the JSON-RPC data channel label.
	rpcChannelLabel = "rpc"
	// hidChannelLabel is the HID input data channel label.
	hidChannelLabel = "hidrpc"
	// hidUnreliableOrderedLabel and hidUnreliableUnorderedLabel are the
	// partially reliable HID channels the device also accepts.
	hidUnreliableOrderedLabel   = "hidrpc-unreliable-ordered"
	hidUnreliableUnorderedLabel = "hidrpc-unreliable-nonordered"
)

// ErrSessionTakenOver reports that another client replaced this session (the
// device answers 410 Gone to /webrtc/events).
var ErrSessionTakenOver = errors.New("jetkvm: session replaced by another client")

// SessionOptions configures Connect.
type SessionOptions struct {
	// Timeout bounds login, signalling and data-channel setup. A non-positive
	// value uses 20s.
	Timeout time.Duration
	// PollInterval is the delay between event polls. A non-positive value uses
	// 200ms.
	PollInterval time.Duration
	// DisableVideo skips reading the H.264 video track. Screenshots require it.
	DisableVideo bool
	// Debugf receives connection progress lines.
	Debugf func(string, ...any)
}

// sessionCreate is the body of POST /webrtc/session.
type sessionCreate struct {
	Session                     string `json:"session"`
	Generation                  uint32 `json:"generation"`
	Policy                      string `json:"policy"`
	SenderPlayoutDelayRequested bool   `json:"senderPlayoutDelayRequested"`
	ClientAddress               string `json:"clientAddress"`
	DeviceAddress               string `json:"deviceAddress"`
	CandidatePolicy             string `json:"candidatePolicy"`
}

// signalEvent is one message from GET /webrtc/events.
type signalEvent struct {
	Generation uint32 `json:"generation"`
	Type       string `json:"type"`
	SDP        string `json:"sdp"`
	Candidate  string `json:"candidate"`
}

// Event is a JSON-RPC notification pushed by the device on the rpc channel.
type Event struct {
	// Method is the notification name (for example "videoInputState").
	Method string
	// Params is the raw JSON parameter value.
	Params json.RawMessage
}

// rpcResponse is the decoded JSON-RPC reply for one request.
type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *rpcError       `json:"error"`
}

// rpcError is the JSON-RPC error object.
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    string `json:"data"`
}

// RPCError is returned when the device answers a JSON-RPC request with error.
type RPCError struct {
	Method  string
	Code    int
	Message string
	Data    string
}

// Error implements the error interface.
func (e *RPCError) Error() string {
	msg := fmt.Sprintf("jetkvm: rpc %s: %s (code %d)", e.Method, e.Message, e.Code)
	if e.Data != "" {
		msg += ": " + e.Data
	}
	return msg
}

// IsMethodNotFound reports whether the device does not implement the method.
func (e *RPCError) IsMethodNotFound() bool { return e.Code == -32601 }

// Session is one WebRTC session with the device: an rpc data channel carrying
// JSON-RPC, a HID data channel, and (optionally) the H.264 video track.
type Session struct {
	client *Client
	pc     *webrtc.PeerConnection

	rpc *webrtc.DataChannel
	hid *webrtc.DataChannel

	httpSession string
	generation  atomic.Uint32

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	mu       sync.Mutex
	nextID   int64
	pending  map[int64]chan rpcResponse
	closeErr error
	closed   bool

	eventsMu     sync.Mutex
	events       chan Event
	eventsClosed bool

	video *videoSink

	hidMu          sync.Mutex
	hidHandshakeOK bool
	hidHandshakeCh chan struct{}
	hidState       HIDState

	debugf func(string, ...any)
}

// Connect authenticates (if needed), creates a WebRTC session over the device's
// HTTP signalling API and waits until the rpc data channel is open.
//
// The answer is sent with an active DTLS role reversed (setup:passive): the
// Mini's WebRTC stack runs DTLS and SCTP as the client, so the browser-side
// peer must be the DTLS server. Pion does that when the answering role is
// forced to server.
func (c *Client) Connect(ctx context.Context, opts SessionOptions) (*Session, error) {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultConnectTimeout
	}
	interval := opts.PollInterval
	if interval <= 0 {
		interval = defaultPollInterval
	}
	if err := c.EnsureLogin(ctx); err != nil {
		return nil, err
	}

	connectCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var created sessionCreate
	if err := c.postJSON(connectCtx, "/webrtc/session?senderPlayoutDelay=off", nil, &created); err != nil {
		return nil, fmt.Errorf("create webrtc session: %w", err)
	}
	if created.Session == "" {
		return nil, errors.New("jetkvm: webrtc session response had no session id")
	}

	s := &Session{
		client:         c,
		httpSession:    created.Session,
		pending:        make(map[int64]chan rpcResponse),
		events:         make(chan Event, 128),
		done:           make(chan struct{}),
		hidHandshakeCh: make(chan struct{}),
		debugf:         opts.Debugf,
	}
	s.generation.Store(created.Generation)
	s.ctx, s.cancel = context.WithCancel(context.Background())
	if s.debugf == nil {
		s.debugf = func(string, ...any) {}
	}
	s.debugf("jetkvm: signalling session %s generation %d", created.Session, created.Generation)

	if err := s.setupPeer(connectCtx); err != nil {
		s.cancel()
		return nil, err
	}
	if !opts.DisableVideo {
		s.video = newVideoSink(s.debugf)
	}

	go s.pollLoop(interval)
	if err := s.waitReady(connectCtx); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

// setupPeer creates the peer connection, data channels and ICE wiring.
func (s *Session) setupPeer(ctx context.Context) error {
	settingEngine := webrtc.SettingEngine{}
	// The Mini's libpeer stack drives DTLS and SCTP as the client; the
	// answering peer must therefore be the DTLS server (see the package doc).
	if err := settingEngine.SetAnsweringDTLSRole(webrtc.DTLSRoleServer); err != nil {
		return fmt.Errorf("jetkvm: set answering DTLS role: %w", err)
	}
	api := webrtc.NewAPI(webrtc.WithSettingEngine(settingEngine))

	pc, err := api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return fmt.Errorf("jetkvm: create peer connection: %w", err)
	}
	s.pc = pc

	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		s.debugf("jetkvm: peer state %s", state)
		if state == webrtc.PeerConnectionStateFailed {
			s.fail(errors.New("jetkvm: peer connection failed"))
		}
	})
	pc.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		s.debugf("jetkvm: track %s %s", track.Kind(), track.Codec().MimeType)
		switch track.Kind() {
		case webrtc.RTPCodecTypeVideo:
			if s.video != nil {
				s.video.setSSRC(uint32(track.SSRC()))
				go s.video.readLoop(s.ctx, track)
				go s.video.requestKeyframe(s.ctx, s.pc, uint32(track.SSRC()))
			}
		case webrtc.RTPCodecTypeAudio:
			// Drain audio so the RTP pipeline does not back up. The Mini only
			// sends audio when the host audio stream is enabled.
			go drainTrack(s.ctx, track)
		}
	})
	pc.OnICECandidate(func(cand *webrtc.ICECandidate) {
		if cand == nil {
			return
		}
		candidate := cand.ToJSON().Candidate
		if !signalableCandidate(candidate) {
			s.debugf("jetkvm: skipping candidate %q", candidate)
			return
		}
		go s.postSignal(map[string]any{
			"session":    s.httpSession,
			"generation": s.generation.Load(),
			"type":       "candidate",
			"candidate":  candidate,
		})
	})

	// The device is the offerer; it offers one audio and one video m-line plus
	// the SCTP association. Data channels are opened from this side (DCEP) and
	// must exist before the answer is created.
	if s.rpc, err = pc.CreateDataChannel(rpcChannelLabel, nil); err != nil {
		return fmt.Errorf("jetkvm: create rpc channel: %w", err)
	}
	s.rpc.OnMessage(func(msg webrtc.DataChannelMessage) { s.onRPCMessage(msg.Data) })

	if s.hid, err = pc.CreateDataChannel(hidChannelLabel, nil); err != nil {
		return fmt.Errorf("jetkvm: create hid channel: %w", err)
	}
	s.hid.OnMessage(func(msg webrtc.DataChannelMessage) { s.onHIDMessage(msg.Data) })

	ordered := true
	unordered := false
	noRetransmits := uint16(0)
	if _, err := pc.CreateDataChannel(hidUnreliableOrderedLabel, &webrtc.DataChannelInit{
		Ordered: &ordered, MaxRetransmits: &noRetransmits,
	}); err != nil {
		return fmt.Errorf("jetkvm: create unreliable hid channel: %w", err)
	}
	if _, err := pc.CreateDataChannel(hidUnreliableUnorderedLabel, &webrtc.DataChannelInit{
		Ordered: &unordered, MaxRetransmits: &noRetransmits,
	}); err != nil {
		return fmt.Errorf("jetkvm: create unordered hid channel: %w", err)
	}
	return nil
}

// waitReady blocks until the rpc data channel is open and the first HID
// handshake completed (best effort).
func (s *Session) waitReady(ctx context.Context) error {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("jetkvm: waiting for rpc channel: %w", ctx.Err())
		case <-s.done:
			return fmt.Errorf("jetkvm: session closed while connecting: %w", s.Err())
		case <-ticker.C:
			if s.rpc != nil && s.rpc.ReadyState() == webrtc.DataChannelStateOpen {
				go s.hidHandshake()
				return nil
			}
		}
	}
}

// pollLoop polls /webrtc/events until the session ends, handling the device's
// offer, ICE candidates and bye messages.
func (s *Session) pollLoop(interval time.Duration) {
	defer close(s.done)
	answered := false
	for {
		if s.ctx.Err() != nil {
			return
		}
		ev, err := s.pollEvent(s.ctx)
		if err != nil {
			if s.ctx.Err() != nil {
				return
			}
			if errors.Is(err, ErrSessionTakenOver) {
				s.fail(err)
				return
			}
			s.debugf("jetkvm: event poll: %v", err)
			select {
			case <-s.ctx.Done():
				return
			case <-time.After(500 * time.Millisecond):
			}
			continue
		}
		s.generation.Store(ev.Generation)
		switch ev.Type {
		case "offer":
			if err := s.acceptOffer(ev); err != nil {
				s.fail(err)
				return
			}
			answered = true
		case "candidate":
			if ev.Candidate == "" {
				continue
			}
			if err := s.pc.AddICECandidate(webrtc.ICECandidateInit{Candidate: ev.Candidate}); err != nil {
				s.debugf("jetkvm: add remote candidate: %v", err)
			}
		case "bye":
			s.fail(ErrSessionTakenOver)
			return
		case "idle", "":
			// nothing to do
		}
		if !answered {
			continue
		}
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

// pollEvent performs one GET /webrtc/events long poll.
func (s *Session) pollEvent(ctx context.Context) (*signalEvent, error) {
	path := "/webrtc/events?session=" + urlQueryEscape(s.httpSession) + "&t=" + strconv.FormatInt(time.Now().UnixMilli(), 10)
	resp, err := s.client.authed(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return nil, err
	}
	defer drain(resp)
	if resp.StatusCode == http.StatusGone {
		return nil, ErrSessionTakenOver
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, errorFromResponse(resp)
	}
	var ev signalEvent
	if err := json.NewDecoder(resp.Body).Decode(&ev); err != nil {
		return nil, fmt.Errorf("decode event: %w", err)
	}
	return &ev, nil
}

// acceptOffer sets the remote offer, builds the answer and posts it. Candidate
// lines are removed from the answer: the device's HTTP signalling only admits
// candidates submitted through /webrtc/signal.
func (s *Session) acceptOffer(ev *signalEvent) error {
	if ev.SDP == "" {
		return errors.New("jetkvm: offer event had no SDP")
	}
	if err := s.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: ev.SDP}); err != nil {
		return fmt.Errorf("jetkvm: set remote description: %w", err)
	}
	answer, err := s.pc.CreateAnswer(nil)
	if err != nil {
		return fmt.Errorf("jetkvm: create answer: %w", err)
	}
	if err := s.pc.SetLocalDescription(answer); err != nil {
		return fmt.Errorf("jetkvm: set local description: %w", err)
	}
	sdp := stripCandidates(s.pc.LocalDescription().SDP)
	return s.postSignal(map[string]any{
		"session":    s.httpSession,
		"generation": ev.Generation,
		"type":       "answer",
		"sdp":        sdp,
	})
}

// postSignal submits one signalling message.
func (s *Session) postSignal(payload map[string]any) error {
	resp, err := s.client.authed(s.ctx, http.MethodPost, "/webrtc/signal", mustJSON(payload), "application/json")
	if err != nil {
		return err
	}
	defer drain(resp)
	if resp.StatusCode == http.StatusConflict {
		return fmt.Errorf("%w (stale generation)", ErrSessionTakenOver)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("jetkvm: signal %s: %w", payload["type"], errorFromResponse(resp))
	}
	return nil
}

// stripCandidates removes ICE candidate and end-of-candidates lines from an SDP.
func stripCandidates(sdp string) string {
	lines := strings.Split(sdp, "\r\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.HasPrefix(line, "a=candidate:") || strings.HasPrefix(line, "a=end-of-candidates") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\r\n")
}

// signalableCandidate reports whether the Mini's HTTP candidate policy accepts
// the candidate: component 1, UDP, host type, IPv4 or mDNS address.
func signalableCandidate(candidate string) bool {
	fields := strings.Fields(strings.TrimPrefix(candidate, "candidate:"))
	if len(fields) < 8 {
		return false
	}
	if fields[1] != "1" || !strings.EqualFold(fields[2], "udp") || !strings.EqualFold(fields[6], "typ") || !strings.EqualFold(fields[7], "host") {
		return false
	}
	addr := fields[4]
	if strings.HasSuffix(strings.ToLower(addr), ".local") {
		return true
	}
	ip := net.ParseIP(strings.Trim(addr, "[]"))
	return ip != nil && ip.To4() != nil
}

// onRPCMessage dispatches one data-channel message: a reply when it has an id,
// a notification otherwise.
func (s *Session) onRPCMessage(data []byte) {
	var probe struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return
	}
	if len(probe.ID) > 0 && string(probe.ID) != "null" {
		id, ok := parseRPCID(probe.ID)
		if !ok {
			return
		}
		var resp rpcResponse
		if err := json.Unmarshal(data, &resp); err != nil {
			return
		}
		s.mu.Lock()
		ch := s.pending[id]
		delete(s.pending, id)
		s.mu.Unlock()
		if ch != nil {
			ch <- resp
		}
		return
	}
	if probe.Method == "" {
		return
	}
	ev := Event{Method: probe.Method, Params: probe.Params}
	s.eventsMu.Lock()
	defer s.eventsMu.Unlock()
	if s.eventsClosed {
		return
	}
	select {
	case s.events <- ev:
	default:
		s.debugf("jetkvm: dropping event %s (buffer full)", probe.Method)
	}
}

// parseRPCID accepts either a JSON number or string id.
func parseRPCID(raw json.RawMessage) (int64, bool) {
	var n int64
	if err := json.Unmarshal(raw, &n); err == nil {
		return n, true
	}
	var str string
	if err := json.Unmarshal(raw, &str); err == nil {
		v, err := strconv.ParseInt(str, 10, 64)
		if err == nil {
			return v, true
		}
	}
	return 0, false
}

// Call issues a JSON-RPC request and returns its raw result. A nil result is
// returned as the JSON literal null.
func (s *Session) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if s.rpc == nil {
		return nil, errors.New("jetkvm: rpc channel unavailable")
	}
	if params == nil {
		params = map[string]any{}
	}
	s.mu.Lock()
	s.nextID++
	id := s.nextID
	ch := make(chan rpcResponse, 1)
	s.pending[id] = ch
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return nil, fmt.Errorf("jetkvm: session closed: %w", s.Err())
	}

	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
		"id":      id,
	})
	if err != nil {
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
		return nil, fmt.Errorf("jetkvm: marshal %s: %w", method, err)
	}
	if err := s.rpc.SendText(string(payload)); err != nil {
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
		return nil, fmt.Errorf("jetkvm: send %s: %w", method, err)
	}

	select {
	case <-ctx.Done():
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
		return nil, ctx.Err()
	case <-s.done:
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
		return nil, fmt.Errorf("jetkvm: session closed during %s: %w", method, s.Err())
	case resp := <-ch:
		if resp.Error != nil {
			return nil, &RPCError{Method: method, Code: resp.Error.Code, Message: resp.Error.Message, Data: resp.Error.Data}
		}
		if len(resp.Result) == 0 {
			return json.RawMessage("null"), nil
		}
		return resp.Result, nil
	}
}

// CallInto issues a JSON-RPC request and decodes the result into out.
func (s *Session) CallInto(ctx context.Context, method string, params any, out any) error {
	raw, err := s.Call(ctx, method, params)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("jetkvm: decode %s result: %w (result: %s)", method, err, truncate(string(raw), 200))
	}
	return nil
}

// Events returns the notification stream. The channel closes when the session
// ends.
func (s *Session) Events() <-chan Event { return s.events }

// Done returns a channel that is closed when the session ends.
func (s *Session) Done() <-chan struct{} { return s.done }

// Alive reports whether the session is still usable.
func (s *Session) Alive() bool {
	select {
	case <-s.done:
		return false
	default:
		return true
	}
}

// Err returns the error that ended the session, if any.
func (s *Session) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closeErr != nil {
		return s.closeErr
	}
	return errors.New("jetkvm: session closed")
}

// fail records the terminal error and tears the session down.
func (s *Session) fail(err error) {
	s.mu.Lock()
	if s.closeErr == nil {
		s.closeErr = err
	}
	s.mu.Unlock()
	_ = s.Close()
}

// Close shuts the session down and releases the WebRTC resources. It is safe to
// call more than once.
func (s *Session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()

	s.eventsMu.Lock()
	if !s.eventsClosed {
		s.eventsClosed = true
		close(s.events)
	}
	s.eventsMu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
	if s.pc != nil {
		_ = s.pc.Close()
	}
	// Best effort: tell the device the session is over so it can free the peer.
	if s.httpSession != "" {
		payload := mustJSON(map[string]any{
			"session":    s.httpSession,
			"generation": s.generation.Load(),
			"type":       "bye",
		})
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		resp, err := s.client.authed(ctx, http.MethodPost, "/webrtc/signal", payload, "application/json")
		if err == nil {
			drain(resp)
		}
		cancel()
	}
	return nil
}

// Client returns the HTTP client that owns this session.
func (s *Session) Client() *Client { return s.client }

// Generation returns the current signalling generation.
func (s *Session) Generation() uint32 { return s.generation.Load() }

// HTTP generation helper: url.QueryEscape alias kept local to avoid importing
// net/url in several files.
func urlQueryEscape(v string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		c := v[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&0xf])
	}
	return b.String()
}

func mustJSON(v any) []byte {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return data
}

// drainTrack discards RTP packets from a track until the context ends.
func drainTrack(ctx context.Context, track *webrtc.TrackRemote) {
	buf := make([]byte, 1500)
	for {
		if _, _, err := track.Read(buf); err != nil {
			return
		}
		if ctx.Err() != nil {
			return
		}
	}
}
