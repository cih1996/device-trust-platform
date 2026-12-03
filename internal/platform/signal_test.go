package platform

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestSignalKeepsDecodedValuesRaw(t *testing.T) {
	stored := `{"signals":{"sensors":{"status":"available","value":[{"type":1}]},"vpn":{"status":"available","value":true},"bssid":{"status":"unavailable","reason":"no wifi"},"nothing":{"status":"available","value":null}}}`
	var r Report
	if err := json.Unmarshal([]byte(stored), &r); err != nil {
		t.Fatal(err)
	}
	if r.Signals["sensors"].Value != nil {
		t.Fatal("decoded value parsed eagerly")
	}
	if got := r.Signals["sensors"].Get(); !reflect.DeepEqual(got, []any{map[string]any{"type": float64(1)}}) {
		t.Fatalf("sensors = %#v", got)
	}
	if r.Signals["vpn"].Get() != true || r.Signals["bssid"].Get() != nil || r.Signals["nothing"].Get() != nil {
		t.Fatalf("signals = %#v", r.Signals)
	}
	out, err := json.Marshal(r.Signals)
	if err != nil {
		t.Fatal(err)
	}
	var again, want map[string]any
	json.Unmarshal(out, &again)
	json.Unmarshal([]byte(`{"sensors":{"status":"available","value":[{"type":1}]},"vpn":{"status":"available","value":true},"bssid":{"status":"unavailable","reason":"no wifi"},"nothing":{"status":"available"}}`), &want)
	if !reflect.DeepEqual(again, want) {
		t.Fatalf("re-encoded %s", out)
	}
	built, _ := json.Marshal(Signal{Status: "available", Value: false})
	if string(built) != `{"status":"available","value":false}` {
		t.Fatalf("built signal %s", built)
	}
}
