package jetkvm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
)

// KeyframeTimeout bounds how long Screenshot waits for a decodable H.264
// keyframe after asking the device for one.
var KeyframeTimeout = 12 * time.Second

// videoSink depacketizes the device's H.264 RTP stream and keeps the most
// recent complete keyframe access unit (Annex-B, with SPS/PPS in band).
type videoSink struct {
	debugf func(string, ...any)

	mu       sync.Mutex
	au       []byte
	auHasIDR bool
	auHasSPS bool
	auHasPPS bool
	keyframe []byte
	keyAt    time.Time

	frames    atomic.Uint64
	keyframes atomic.Uint64
	sps       []byte
	pps       []byte
	videoSSRC atomic.Uint32
}

// setSSRC records the video track's SSRC for RTCP feedback.
func (v *videoSink) setSSRC(ssrc uint32) { v.videoSSRC.Store(ssrc) }

// ssrc returns the recorded video SSRC.
func (v *videoSink) ssrc() uint32 { return v.videoSSRC.Load() }

func newVideoSink(debugf func(string, ...any)) *videoSink {
	if debugf == nil {
		debugf = func(string, ...any) {}
	}
	return &videoSink{debugf: debugf}
}

// readLoop consumes RTP packets until the track or context ends.
func (v *videoSink) readLoop(ctx context.Context, track *webrtc.TrackRemote) {
	depack := &codecs.H264Packet{}
	buf := make([]byte, 2048)
	for {
		if ctx.Err() != nil {
			return
		}
		n, _, err := track.Read(buf)
		if err != nil {
			if !errors.Is(err, io.EOF) && ctx.Err() == nil {
				v.debugf("jetkvm: video read: %v", err)
			}
			return
		}
		var pkt rtp.Packet
		if err := pkt.Unmarshal(buf[:n]); err != nil {
			continue
		}
		nalu, err := depack.Unmarshal(pkt.Payload)
		if err != nil {
			v.debugf("jetkvm: depacketize: %v", err)
			continue
		}
		if len(nalu) > 0 {
			v.appendNALU(nalu)
		}
		if pkt.Marker {
			v.finishAccessUnit()
		}
	}
}

// requestKeyframe periodically asks the device for an IDR frame (PLI) until one
// arrives, then stops.
func (v *videoSink) requestKeyframe(ctx context.Context, pc *webrtc.PeerConnection, ssrc uint32) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		if v.keyframeCount() > 0 {
			return
		}
		pli := &rtcp.PictureLossIndication{MediaSSRC: ssrc}
		if err := pc.WriteRTCP([]rtcp.Packet{pli}); err != nil {
			v.debugf("jetkvm: PLI: %v", err)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// appendNALU appends one Annex-B access unit fragment and records its type.
func (v *videoSink) appendNALU(nalu []byte) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.au = append(v.au, nalu...)
	for _, typ := range naluTypes(nalu) {
		switch typ {
		case 5:
			v.auHasIDR = true
		case 7:
			v.auHasSPS = true
			v.sps = append([]byte(nil), findNALU(nalu, 7)...)
		case 8:
			v.auHasPPS = true
			v.pps = append([]byte(nil), findNALU(nalu, 8)...)
		}
	}
}

// finishAccessUnit promotes a complete IDR access unit to the keyframe slot.
func (v *videoSink) finishAccessUnit() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.frames.Add(1)
	if len(v.au) == 0 {
		return
	}
	if v.auHasIDR && (v.auHasSPS && v.auHasPPS) {
		v.keyframe = append([]byte(nil), v.au...)
		v.keyAt = time.Now()
		v.keyframes.Add(1)
	} else if v.auHasIDR && len(v.sps) > 0 && len(v.pps) > 0 {
		// The parameter sets came in an earlier packet; prepend them so the
		// access unit is self-contained for the decoder.
		au := make([]byte, 0, len(v.sps)+len(v.pps)+len(v.au)+8)
		au = appendAnnexB(au, v.sps)
		au = appendAnnexB(au, v.pps)
		au = append(au, v.au...)
		v.keyframe = au
		v.keyAt = time.Now()
		v.keyframes.Add(1)
	}
	v.au = v.au[:0]
	v.auHasIDR = false
	v.auHasSPS = false
	v.auHasPPS = false
}

// keyframeCount returns how many keyframes have been captured.
func (v *videoSink) keyframeCount() uint64 { return v.keyframes.Load() }

// FrameCount returns how many access units have been captured.
func (v *videoSink) FrameCount() uint64 { return v.frames.Load() }

// LatestKeyframe returns the newest complete keyframe and its capture time.
func (v *videoSink) LatestKeyframe() ([]byte, time.Time, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.keyframe) == 0 {
		return nil, time.Time{}, false
	}
	return append([]byte(nil), v.keyframe...), v.keyAt, true
}

// VideoStats reports the video capture counters.
type VideoStats struct {
	Frames    uint64 `json:"frames"`
	Keyframes uint64 `json:"keyframes"`
}

// VideoStats returns the current video counters.
func (s *Session) VideoStats() VideoStats {
	if s.video == nil {
		return VideoStats{}
	}
	return VideoStats{Frames: s.video.FrameCount(), Keyframes: s.video.keyframeCount()}
}

// Screenshot captures one decoded frame as JPEG.
//
// The device streams H.264; a JPEG therefore needs a decoder. kvm-cli uses the
// external ffmpeg binary (found on PATH or via $KVM_FFMPEG). A keyframe is
// requested from the device first so the returned frame reflects the current
// screen rather than the first frame of the session.
func (s *Session) Screenshot(ctx context.Context) ([]byte, error) {
	if s.video == nil {
		return nil, errors.New("jetkvm: video capture is disabled for this session")
	}
	requested := time.Now()
	_ = s.RequestKeyframe()
	keyframe, err := s.waitKeyframeAfter(ctx, requested)
	if err != nil {
		return nil, err
	}
	return decodeJPEG(ctx, keyframe)
}

// RequestKeyframe asks the device for an IDR frame (RTCP PLI).
func (s *Session) RequestKeyframe() error {
	if s.pc == nil || s.video == nil {
		return errors.New("jetkvm: video capture is disabled for this session")
	}
	ssrc := s.video.ssrc()
	if ssrc == 0 {
		return errors.New("jetkvm: video track not established yet")
	}
	pli := &rtcp.PictureLossIndication{MediaSSRC: ssrc}
	return s.pc.WriteRTCP([]rtcp.Packet{pli})
}

// waitKeyframeAfter blocks until a keyframe captured at or after "after" is
// available, so Screenshot returns the current screen.
func (s *Session) waitKeyframeAfter(ctx context.Context, after time.Time) ([]byte, error) {
	if frame, at, ok := s.video.LatestKeyframe(); ok && !at.Before(after.Add(-50*time.Millisecond)) {
		return frame, nil
	}
	// Keep asking while waiting: PLIs can be lost, and the encoder may be busy.
	go func() {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.done:
				return
			case <-ticker.C:
				if _, at, ok := s.video.LatestKeyframe(); ok && !at.Before(after) {
					return
				}
				_ = s.RequestKeyframe()
			}
		}
	}()
	deadline := time.NewTimer(KeyframeTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-s.done:
			return nil, fmt.Errorf("jetkvm: session closed while waiting for video: %w", s.Err())
		case <-deadline.C:
			return nil, fmt.Errorf("jetkvm: no H.264 keyframe within %s", KeyframeTimeout)
		case <-ticker.C:
			if frame, at, ok := s.video.LatestKeyframe(); ok && !at.Before(after) {
				return frame, nil
			}
		}
	}
}

// decodeJPEG converts one Annex-B H.264 access unit to JPEG with ffmpeg.
func decodeJPEG(ctx context.Context, annexB []byte) ([]byte, error) {
	ffmpeg, err := findFFmpeg()
	if err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, ffmpeg,
		"-hide_banner", "-loglevel", "error",
		"-f", "h264", "-i", "pipe:0",
		"-frames:v", "1",
		"-f", "image2pipe", "-c:v", "mjpeg", "-q:v", "2",
		"pipe:1",
	)
	cmd.Stdin = bytes.NewReader(annexB)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := bytes.TrimSpace(stderr.Bytes())
		if len(msg) == 0 {
			msg = []byte(err.Error())
		}
		return nil, fmt.Errorf("jetkvm: decode H.264 with ffmpeg: %s", msg)
	}
	if stdout.Len() == 0 {
		return nil, errors.New("jetkvm: ffmpeg produced no JPEG")
	}
	return stdout.Bytes(), nil
}

// ffmpegOverride returns the $KVM_FFMPEG override, when set.
func ffmpegOverride() string {
	return strings.TrimSpace(os.Getenv("KVM_FFMPEG"))
}

// findFFmpeg locates the ffmpeg binary.
func findFFmpeg() (string, error) {
	if override := ffmpegOverride(); override != "" {
		if _, err := exec.LookPath(override); err != nil {
			return "", fmt.Errorf("jetkvm: $KVM_FFMPEG=%q not found: %w", override, err)
		}
		return override, nil
	}
	path, err := exec.LookPath("ffmpeg")
	if err != nil {
		return "", errors.New("jetkvm: screenshots need ffmpeg (install it or set KVM_FFMPEG); " +
			"JetKVM Mini streams H.264, which must be decoded to a still image")
	}
	return path, nil
}

// naluTypes returns the H.264 NAL unit types found in an Annex-B buffer.
func naluTypes(annexB []byte) []int {
	var types []int
	for i := 0; i+3 < len(annexB); i++ {
		if annexB[i] == 0 && annexB[i+1] == 0 && annexB[i+2] == 1 {
			typ := int(annexB[i+3] & 0x1f)
			types = append(types, typ)
			i += 3
		}
	}
	return types
}

// findNALU returns the Annex-B bytes of the first NALU of the given type.
func findNALU(annexB []byte, want int) []byte {
	for i := 0; i+3 < len(annexB); i++ {
		if annexB[i] == 0 && annexB[i+1] == 0 && annexB[i+2] == 1 {
			typ := int(annexB[i+3] & 0x1f)
			if typ != want {
				i += 3
				continue
			}
			start := i
			if start > 0 && annexB[start-1] == 0 {
				start--
			}
			for j := start + 3; j+3 < len(annexB); j++ {
				if annexB[j] == 0 && annexB[j+1] == 0 && annexB[j+2] == 1 {
					end := j
					// A 4-byte start code (00 00 00 01) matches at its second
					// zero; drop the leading zero from the previous NALU.
					if end > start && annexB[end-1] == 0 {
						end--
					}
					return annexB[start:end]
				}
			}
			return annexB[start:]
		}
	}
	return nil
}

// appendAnnexB appends a NALU with a 4-byte start code, normalising any start
// code the NALU already carries.
func appendAnnexB(dst, nalu []byte) []byte {
	for len(nalu) > 3 && nalu[0] == 0 && nalu[1] == 0 && (nalu[2] == 1 || (nalu[2] == 0 && nalu[3] == 1)) {
		if nalu[2] == 1 {
			nalu = nalu[3:]
		} else {
			nalu = nalu[4:]
		}
	}
	dst = append(dst, 0, 0, 0, 1)
	return append(dst, nalu...)
}
