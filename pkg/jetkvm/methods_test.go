package jetkvm

import "testing"

func TestMethodCatalog(t *testing.T) {
	seen := map[string]bool{}
	for _, m := range Methods {
		if m.Name == "" {
			t.Error("method with an empty name")
		}
		if seen[m.Name] {
			t.Errorf("duplicate method %q", m.Name)
		}
		seen[m.Name] = true
		if m.Summary == "" {
			t.Errorf("method %q has no summary", m.Name)
		}
	}
	// A few methods every JetKVM Mini must implement.
	for _, name := range []string{"ping", "getLocalVersion", "getDeviceCapabilities", "getVideoState", "absMouseReport", "mountWithHTTP", "getWakeOnLanDevices"} {
		if _, ok := LookupMethod(name); !ok {
			t.Errorf("catalog is missing %q", name)
		}
	}
	if len(MethodNames()) != len(Methods) {
		t.Errorf("MethodNames length %d != %d", len(MethodNames()), len(Methods))
	}
}

func TestMethodCatalogMutating(t *testing.T) {
	readOnly := MethodsCatalog(false)
	mutating := MethodsCatalog(true)
	if len(readOnly)+len(mutating) != len(Methods) {
		t.Fatalf("catalog split %d + %d != %d", len(readOnly), len(mutating), len(Methods))
	}
	if _, ok := LookupMethod("factoryReset"); !ok {
		t.Fatal("factoryReset missing")
	}
	for _, m := range mutating {
		if m.Name == "ping" {
			t.Error("ping is marked mutating")
		}
	}
}
