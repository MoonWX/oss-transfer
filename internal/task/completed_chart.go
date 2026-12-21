package task

import "github.com/MoonWX/oss-transfer/internal/state"

const completedCharts = "master-task-completed-charts"

// Each completed task owns at most one compressed chart. Check the tombstone
// inside the transaction so a late flush cannot recreate a purged chart.
func (r *Repository) SaveCompletedChart(id int64, generation uint64, data []byte) error {
	return r.store.Update(func(tx *state.Tx) error {
		p, err := get(tx, id)
		if err != nil {
			return err
		}
		if p.Generation != generation || p.Status != "COMPLETED" || p.Purged {
			return nil
		}
		return tx.Put(completedCharts, key(id), data)
	})
}

func (r *Repository) CompletedChart(id int64) (data []byte, err error) {
	err = r.store.View(func(tx *state.Tx) error {
		_, err := tx.Get(completedCharts, key(id), &data)
		return err
	})
	return
}
