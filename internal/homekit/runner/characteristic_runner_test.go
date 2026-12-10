package runner

import (
	"testing"
	"time"

	"github.com/brutella/hap/characteristic"
	"github.com/waynezhang/homekit-proxy/internal/config"
)

// Before this test, GetLastValue ran the getter when there was no value yet,
// so the web UI's /s/all hung for as long as a slow getter took.
func TestGetLastValueNeverRunsTheGetter(t *testing.T) {
	cfg := &config.CharacteristicsConfig{Type: "On", Get: "sleep 5; echo true"}
	r := NewCharacteristicRunner("lamp", "", "", cfg, characteristic.NewOn().C, nil)

	start := time.Now()
	if v := r.GetLastValue(); v != nil {
		t.Errorf("value before any poll = %v, want nil", v)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("GetLastValue blocked for %v", d)
	}
}
