package nodecontrol

import (
	"context"
	"errors"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/state"
)

func TestAdaptivePreservesExistingManualLimits(t *testing.T) {
	f := newFixture(t, Options{})
	if !f.controller.Config().AdaptiveConcurrency {
		t.Fatal("a new Agent must start with adaptive admission")
	}
	ctx := context.Background()
	c, o, fin := 12, 7, 5
	manual, auto := false, true
	_, err := f.controller.UpdateConfig(ctx, ConfigChange{AdaptiveConcurrency: &manual, MaxConcurrentChildren: &c, ObjectsPerChild: &o, MaxConcurrentFinalizations: &fin})
	must(t, err)
	// A settings record from before the new field existed.
	must(t, f.controller.Close())
	f.controller = nil
	must(t, f.db.Update(func(tx *state.Tx) error {
		var cfg map[string]any
		if _, err := tx.Get("node-control", "settings", &cfg); err != nil {
			return err
		}
		delete(cfg, "adaptiveConcurrency")
		return tx.Put("node-control", "settings", cfg)
	}))
	f.controller, err = New(f.db, f.limits, f.options)
	must(t, err)
	check := func(want bool) {
		t.Helper()
		cfg := f.controller.Config()
		if cfg.AdaptiveConcurrency != want || cfg.MaxConcurrentChildren != c || cfg.ObjectsPerChild != o || cfg.MaxConcurrentFinalizations != fin {
			t.Fatal(cfg)
		}
	}
	check(false)
	bad := 65
	_, err = f.controller.UpdateConfig(ctx, ConfigChange{AdaptiveConcurrency: &auto, ObjectsPerChild: &bad})
	if !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	check(false)
	_, err = f.controller.UpdateConfig(ctx, ConfigChange{AdaptiveConcurrency: &auto})
	must(t, err)
	_, err = f.controller.UpdateConfig(ctx, ConfigChange{MaxConcurrentScans: &c})
	must(t, err)
	f.restart(t, func(*Options) {})
	check(true)
	_, err = f.controller.UpdateConfig(ctx, ConfigChange{AdaptiveConcurrency: &manual})
	must(t, err)
	f.restart(t, func(*Options) {})
	check(false)
}
