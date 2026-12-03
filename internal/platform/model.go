package platform

import (
	"encoding/json"
	"fmt"
	"time"
)

type App struct {
	ID        string       `json:"id"`
	TeamID    string       `json:"teamId,omitempty"`
	Name      string       `json:"name"`
	Package   string       `json:"package"`
	KeyHash   string       `json:"keyHash,omitempty"`
	CreatedAt time.Time    `json:"createdAt"`
	Policy    *Policy      `json:"policy,omitempty"`
	Security  *AppSecurity `json:"security,omitempty"`
}

// Signal is one collected item of a report. A decoded signal keeps its value
// as raw JSON and parses it only when read through Get: the console scans
// every stored report, and parsing all values (sensor and package lists
// above all) took over a gigabyte. Value is only for building signals in
// code; read values with Get.
type Signal struct {
	Status string
	Value  any
	Reason string
	raw    json.RawMessage
}

type signalJSON struct {
	Status string          `json:"status"`
	Value  json.RawMessage `json:"value,omitempty"`
	Reason string          `json:"reason,omitempty"`
}

// Get returns the signal's value, parsing it if the signal was decoded.
func (s Signal) Get() any {
	if s.raw == nil {
		return s.Value
	}
	var v any
	if err := json.Unmarshal(s.raw, &v); err != nil {
		panic(fmt.Sprintf("signal value no longer parses: %v", err)) // it parsed as part of the report
	}
	return v
}

func (s *Signal) UnmarshalJSON(b []byte) error {
	var j signalJSON
	if err := json.Unmarshal(b, &j); err != nil {
		return err
	}
	*s = Signal{Status: j.Status, Reason: j.Reason}
	if len(j.Value) > 0 && string(j.Value) != "null" {
		s.raw = j.Value
	}
	return nil
}

func (s Signal) MarshalJSON() ([]byte, error) {
	j := signalJSON{Status: s.Status, Reason: s.Reason, Value: s.raw}
	if s.raw == nil && s.Value != nil {
		b, err := json.Marshal(s.Value)
		if err != nil {
			return nil, err
		}
		j.Value = b
	}
	return json.Marshal(j)
}

type Report struct {
	Purpose        string              `json:"purpose,omitempty"`
	Resources      *ResourceAssessment `json:"resources,omitempty"`
	DeviceID       string              `json:"deviceId,omitempty"`
	LinkID         string              `json:"linkId,omitempty"`
	ID             string              `json:"id"`
	AppID          string              `json:"appId"`
	InstallationID string              `json:"installationId"`
	Package        string              `json:"package"`
	Signals        map[string]Signal   `json:"signals"`
	ObservedIP     string              `json:"observedIp"`
	ReceivedAt     time.Time           `json:"receivedAt"`
	Proof          *ReportProof        `json:"proof,omitempty"`
	Recovery       *ReportRecovery     `json:"recovery,omitempty"`
}
type Event struct {
	Resources      *ResourceAssessment `json:"resources,omitempty"`
	DeviceID       string              `json:"deviceId,omitempty"`
	ID             string              `json:"id"`
	BusinessID     string              `json:"eventId,omitempty"`
	AppID          string              `json:"appId"`
	ReportID       string              `json:"reportId"`
	AccountID      string              `json:"accountId"`
	Type           string              `json:"type"`
	ClientIP       string              `json:"clientIp"`
	InstallationID string              `json:"installationId"`
	Score          int                 `json:"score"`
	Decision       string              `json:"decision"`
	Reasons        []string            `json:"reasons"`
	ModelVersion   string              `json:"modelVersion"`
	ReceivedAt     time.Time           `json:"receivedAt"`
	Context        BusinessContext     `json:"context"`
	Scene          string              `json:"scene"`
	Action         string              `json:"action"`
	Mode           string              `json:"mode"`
	Hits           []RuleHit           `json:"hits"`
	MissingFields  []string            `json:"missingFields"`
	PolicySnapshot Policy              `json:"policy"`
	ReportProof    *ReportProof        `json:"reportProof,omitempty"`
}

// These are explainable trial rules, not a calibrated fraud probability.
func evaluate(e *Event, r Report, history []Event) {
	evaluateBusiness(e, r, history, nil, DefaultPolicy())
}

func evaluateDevice(e *Event, r Report, history []Event, add func(int, string)) {
	if s := r.Signals["debugger"]; s.Status == "available" && s.Get() == true {
		add(15, "debugger")
	}
	if s := r.Signals["emulatorHint"]; s.Status == "available" && s.Get() == true {
		add(20, "emulator_hint")
	}
	if s := r.Signals["vpn"]; s.Status == "available" && s.Get() == true {
		add(5, "vpn")
	}
	if r.Package != "" && r.Signals["expectedPackage"].Get() == false {
		add(30, "package_mismatch")
	}
	if s := r.Signals["expectedSigner"]; s.Status == "available" && s.Get() == false {
		add(40, "app_signature_mismatch")
	}
	if r.Proof != nil {
		switch r.Proof.Issue {
		case "app_mismatch":
			add(60, "attested_app_mismatch")
		case "revoked":
			add(40, "attestation_revoked")
		case "boot_unlocked":
			add(25, "attested_boot_unlocked")
		case "counter_replay":
			add(60, "app_attest_counter_replay")
		case "assertion_invalid":
			add(40, "app_attest_assertion_invalid")
		}
	}
	runtimeIntegrity(r, add)
	iosIntegrity(r, add)
	accounts := map[string]bool{e.AccountID: true}
	count := 0
	for _, old := range history {
		if old.AppID != e.AppID || old.InstallationID != e.InstallationID {
			continue
		}
		age := e.ReceivedAt.Sub(old.ReceivedAt)
		if age >= 0 && age < 24*time.Hour {
			accounts[old.AccountID] = true
		}
		if age >= 0 && age < time.Minute {
			count++
		}
	}
	if len(accounts) >= 4 {
		add(35, "multiple_accounts_24h")
	}
	if count >= 10 {
		add(35, "frequent_events_1m")
	}
}

func signalMap(r Report, key string) map[string]any {
	if s := r.Signals[key]; s.Status == "available" {
		if v, ok := s.Get().(map[string]any); ok {
			return v
		}
	}
	return nil
}

func signalTrue(r Report, key string) bool {
	s := r.Signals[key]
	return s.Status == "available" && s.Get() == true
}

// runtimeIntegrity scores traces of debugging, hooking, emulation and app
// cloning. Each is an observation an attacker can hide, never proof of fraud.
func runtimeIntegrity(r Report, add func(int, string)) {
	if native := signalMap(r, "integrityNative"); native != nil {
		if pid, _ := native["tracerPid"].(float64); pid > 0 {
			add(25, "native_debugger")
		}
		if hooks, _ := native["hooks"].([]any); len(hooks) > 0 {
			add(40, "hook_framework")
		} else if threads, _ := native["hookThreads"].([]any); len(threads) > 0 {
			add(30, "hook_threads")
		}
		if traits, _ := native["emulator"].([]any); len(traits) > 0 {
			add(35, "emulator_traits")
		}
	}
	if machine, _ := signalMap(r, "resourceNative")["machine"].(string); machine == "x86_64" || machine == "i686" {
		add(15, "x86_runtime")
	}
	if s := r.Signals["sensors"]; s.Status == "available" {
		sensors, _ := s.Get().([]any)
		accelerometer := false
		for _, item := range sensors {
			if sensor, ok := item.(map[string]any); ok && sensor["type"] == float64(1) {
				accelerometer = true
			}
		}
		if !accelerometer {
			add(15, "missing_motion_sensor")
		}
	}
	if signalTrue(r, "appDebuggable") {
		add(30, "app_debuggable")
	}
	if _, ok := signalMap(r, "httpProxy")["host"]; ok {
		add(10, "http_proxy")
	}
	if sandbox := signalMap(r, "appSandbox"); sandbox != nil {
		if sandbox["ownDataDir"] == false {
			add(30, "virtual_container")
		} else if user, _ := sandbox["userId"].(float64); user != 0 {
			add(5, "secondary_user")
		}
	}
	if signalTrue(r, "adbEnabled") {
		add(5, "adb_enabled")
	}
	environmentConsistency(r, add)
	toolingSignals(r, add)
}

// iosIntegrity scores the iOS SDK's runtime signals. Assistive features that
// many people use daily (AssistiveTouch, VoiceOver) are reported but not scored.
func iosIntegrity(r Report, add func(int, string)) {
	if stringSignal(r, "platform") != "ios" {
		return
	}
	list := func(m map[string]any, key string) []any { v, _ := m[key].([]any); return v }
	if jb := signalMap(r, "jailbreak"); jb != nil {
		native, foundation := list(jb, "nativePaths"), list(jb, "foundationPaths")
		escape, _ := jb["sandboxEscape"].(bool)
		if len(native) > 0 || len(foundation) > 0 || escape {
			add(60, "ios_jailbreak")
		}
		// The same files read through libc and Foundation disagree: one layer is hooked.
		if len(native) != len(foundation) {
			add(40, "ios_layer_mismatch")
		}
	}
	if in := signalMap(r, "injection"); in != nil {
		insert, _ := in["dyldInsert"].(bool)
		if len(list(in, "hookImages")) > 0 || insert {
			add(60, "ios_injected_library")
		}
		if frida, _ := in["fridaPort"].(bool); frida {
			add(30, "frida_default_port")
		}
	}
	if a := signalMap(r, "iosAccessibility"); a != nil {
		if on, _ := a["switchControl"].(bool); on {
			add(20, "ios_switch_control")
		}
	}
	if p := signalMap(r, "peripherals"); p != nil {
		keyboard, _ := p["keyboard"].(bool)
		mice, _ := p["mice"].(float64)
		if keyboard || mice > 0 {
			add(15, "ios_hid_input")
		}
	}
	// An App Store build whose executable is no longer encrypted was dumped and re-signed.
	if app := signalMap(r, "application"); app != nil && app["installer"] == "appstore" {
		if cryptid, ok := app["cryptid"].(float64); ok && cryptid == 0 {
			add(50, "ios_binary_decrypted")
		}
	}
}
