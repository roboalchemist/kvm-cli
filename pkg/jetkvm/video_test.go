package jetkvm

import (
	"bytes"
	"net/http"
	"testing"
)

func TestNALUHelpers(t *testing.T) {
	// SPS, PPS and an IDR NALU in Annex-B form.
	sps := []byte{0, 0, 0, 1, 0x67, 0x4d, 0x00, 0x1f}
	pps := []byte{0, 0, 0, 1, 0x68, 0xee, 0x3c}
	idr := []byte{0, 0, 0, 1, 0x65, 0x88, 0x84}
	au := append(append(append([]byte{}, sps...), pps...), idr...)

	types := naluTypes(au)
	want := []int{7, 8, 5}
	if len(types) != len(want) {
		t.Fatalf("naluTypes = %v, want %v", types, want)
	}
	for i := range want {
		if types[i] != want[i] {
			t.Fatalf("naluTypes = %v, want %v", types, want)
		}
	}
	if got := findNALU(au, 7); !bytes.Equal(got, sps) {
		t.Fatalf("findNALU(7) = % x, want % x", got, sps)
	}
	if got := findNALU(au, 8); !bytes.Equal(got, pps) {
		t.Fatalf("findNALU(8) = % x, want % x", got, pps)
	}
	if got := findNALU(au, 6); got != nil {
		t.Fatalf("findNALU(6) = % x, want nil", got)
	}
}

func TestAppendAnnexB(t *testing.T) {
	// A NALU that already carries a 3-byte start code is normalised to 4.
	got := appendAnnexB(nil, []byte{0, 0, 1, 0x65, 0x01})
	if want := []byte{0, 0, 0, 1, 0x65, 0x01}; !bytes.Equal(got, want) {
		t.Fatalf("appendAnnexB = % x, want % x", got, want)
	}
	// A bare NALU gets a start code.
	got = appendAnnexB([]byte{0xaa}, []byte{0x65})
	if want := []byte{0xaa, 0, 0, 0, 1, 0x65}; !bytes.Equal(got, want) {
		t.Fatalf("appendAnnexB = % x, want % x", got, want)
	}
}

func TestVideoSinkKeyframe(t *testing.T) {
	s := newVideoSink(t.Logf)
	sps := []byte{0, 0, 0, 1, 0x67, 0x01}
	pps := []byte{0, 0, 0, 1, 0x68, 0x02}
	idr := []byte{0, 0, 0, 1, 0x65, 0x03}
	s.appendNALU(sps)
	s.appendNALU(pps)
	s.appendNALU(idr)
	s.finishAccessUnit()

	frame, _, ok := s.LatestKeyframe()
	if !ok {
		t.Fatal("no keyframe captured")
	}
	if !bytes.Equal(frame, append(append(append([]byte{}, sps...), pps...), idr...)) {
		t.Fatalf("keyframe = % x", frame)
	}
	if s.keyframeCount() != 1 || s.FrameCount() != 1 {
		t.Fatalf("counters = %d frames, %d keyframes", s.FrameCount(), s.keyframeCount())
	}

	// A non-IDR access unit must not replace the keyframe.
	s.appendNALU([]byte{0, 0, 0, 1, 0x41, 0x05})
	s.finishAccessUnit()
	if s.keyframeCount() != 1 {
		t.Fatalf("a P-frame replaced the keyframe")
	}
	if s.FrameCount() != 2 {
		t.Fatalf("frame count = %d, want 2", s.FrameCount())
	}
}

func TestVideoSinkUsesCachedParameterSets(t *testing.T) {
	s := newVideoSink(nil)
	s.appendNALU([]byte{0, 0, 0, 1, 0x67, 0x01})
	s.appendNALU([]byte{0, 0, 0, 1, 0x68, 0x02})
	s.finishAccessUnit() // no IDR: nothing stored, SPS/PPS cached
	s.appendNALU([]byte{0, 0, 0, 1, 0x65, 0x03})
	s.finishAccessUnit()

	frame, _, ok := s.LatestKeyframe()
	if !ok {
		t.Fatal("no keyframe captured from cached parameter sets")
	}
	if len(frame) != 18 {
		t.Fatalf("keyframe length = %d, want 18", len(frame))
	}
	if naluTypes(frame)[0] != 7 || naluTypes(frame)[1] != 8 || naluTypes(frame)[2] != 5 {
		t.Fatalf("keyframe NALUs = %v", naluTypes(frame))
	}
}

func TestAPIErrorMethods(t *testing.T) {
	e := &APIError{Status: http.StatusUnauthorized, Body: "nope"}
	if !e.IsUnauthorized() || e.IsNotFound() {
		t.Fatalf("status helpers wrong: %+v", e)
	}
	if e.Error() == "" {
		t.Fatal("empty error string")
	}
}

func TestRPCErrorMessage(t *testing.T) {
	e := &RPCError{Method: "getX", Code: -32601, Message: "Method not found", Data: "unknown"}
	if !e.IsMethodNotFound() {
		t.Fatal("IsMethodNotFound = false for -32601")
	}
	if got := e.Error(); got == "" {
		t.Fatal("empty error string")
	}
}
