package nodecontrol

import (
	"context"
	"errors"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/state"
)

func TestFinalizationSettingsAreIndependentAndRecoverInvalidLimits(t *testing.T) {
	f := newFixture(t, Options{})
	ctx := context.Background()
	limit, scans := 128, 5
	saved, err := f.controller.UpdateConfig(ctx, ConfigChange{MaxConcurrentFinalizations: &limit, MaxConcurrentScans: &scans})
	must(t, err)
	if saved.MaxConcurrentFinalizations != 128 || saved.MaxConcurrentScans != 5 {
		t.Fatal(saved)
	}
	invalid := 129
	if _, err := f.controller.UpdateConfig(ctx, ConfigChange{MaxConcurrentFinalizations: &invalid, ObjectsPerChild: &scans}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, changed := f.controller.SavedConcurrency(); changed {
		t.Fatal("invalid edit was partly applied")
	}
	f.restart(t, func(*Options) {})
	if f.controller.Config().MaxConcurrentFinalizations != 128 {
		t.Fatal("invalid edit replaced manual setting")
	}
	auto := 0
	_, err = f.controller.UpdateConfig(ctx, ConfigChange{MaxConcurrentFinalizations: &auto})
	must(t, err)
	f.restart(t, func(*Options) {})
	if f.controller.Config().MaxConcurrentFinalizations != 0 {
		t.Fatal("automatic setting was not retained")
	}
	must(t, f.controller.Close())
	f.controller = nil
	must(t, f.db.Update(func(tx *state.Tx) error {
		var settings persisted
		if _, err := tx.Get("node-control", "settings", &settings); err != nil {
			return err
		}
		settings.FinalizationConcurrency = -1
		return tx.Put("node-control", "settings", settings)
	}))
	f.controller, err = New(f.db, f.limits, f.options)
	must(t, err)
	if config := f.controller.Config(); config.MaxConcurrentFinalizations != 0 || config.MaxConcurrentScans != scans {
		t.Fatal(config)
	}
}
