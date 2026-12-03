package platform

import (
	"errors"
	"os"
	"testing"
)

func TestCachedKindsFollowWrites(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = s.create("reports", "a", Report{ID: "a"}); err != nil {
		t.Fatal(err)
	}
	if got, err := records[Report](s, "reports"); err != nil || len(got) != 1 {
		t.Fatalf("loaded %v %v", got, err)
	}
	if err = s.create("reports", "b", Report{ID: "b", Signals: map[string]Signal{"vpn": {Status: "available", Value: true}}}); err != nil {
		t.Fatal(err)
	}
	if err = s.create("reports", "b", Report{ID: "other"}); !errors.Is(err, os.ErrExist) {
		t.Fatalf("second create: %v", err)
	}
	got, err := records[Report](s, "reports")
	if err != nil || len(got) != 2 {
		t.Fatalf("after writes %v %v", got, err)
	}
	for _, r := range got {
		if r.ID == "other" || (r.ID == "b" && r.Signals["vpn"].Get() != true) {
			t.Fatalf("cached %+v", r)
		}
	}
}
