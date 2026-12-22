package task

import (
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"

	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/state"
)

// The Agent record carries the same immutable assignment as Child.Job. Keep
// one copy on disk and restore it on read; public JSON remains unchanged.
// The ranged-download choice may differ between the two (the Master stores
// the task's choice, the Agent the delivered form, see sameWork), so it is
// compared separately and the record's value is kept beside the reference.
func (c Child) MarshalStateJSON() ([]byte, error) {
	type fields Child
	var record json.Marshaler
	var recordRanged *string
	referenced := false
	if c.Record != nil {
		if c.Job.ChildID != "" && reflect.DeepEqual(sameWork(c.Job), sameWork(c.Record.Job)) {
			raw, err := c.Record.MarshalStateJSONWithoutJob()
			if err != nil {
				return nil, err
			}
			record, referenced = json.RawMessage(raw), true
			if c.Record.Job.RangedDownload != c.Job.RangedDownload {
				value := c.Record.Job.RangedDownload
				recordRanged = &value
			}
		} else {
			record = state.ForStorage(*c.Record)
		}
	}
	return json.Marshal(struct {
		fields
		Job                  json.Marshaler `json:"job"`
		Record               json.Marshaler `json:"record,omitempty"`
		RecordJobRef         bool           `json:"recordJobRef,omitempty"`
		RecordRangedDownload *string        `json:"recordRangedDownload,omitempty"`
	}{fields(c), state.ForStorage(c.Job), record, referenced, recordRanged})
}

// A stored reference needs a second independently mutable job after reading.
// Keep this list in step with Job and Item when they gain reference fields.
func copyAssignment(job execution.Job) execution.Job {
	job.RequestLimits = copyField(job.RequestLimits)
	job.Items = slices.Clone(job.Items)
	for i := range job.Items {
		item := &job.Items[i]
		item.Source.Metadata = maps.Clone(item.Source.Metadata)
		item.Source.PendingURL = copyField(item.Source.PendingURL)
		item.Legacy = copyField(item.Legacy)
		item.PreviousCopy = copyField(item.PreviousCopy)
	}
	return job
}

func copyField[T any](src *T) *T {
	if src == nil {
		return nil
	}
	dst := *src
	return &dst
}

func (c *Child) UnmarshalJSON(data []byte) error {
	type fields Child
	// Shadow the record's job field so an explicit null, an empty object
	// and any case variant recognized by encoding/json are all detected in
	// this same pass. Only older or distinct assignments include a second job.
	type record struct {
		execution.Record
		Job json.RawMessage `json:"job"`
	}
	var stored struct {
		fields
		Record               *record `json:"record"`
		RecordJobRef         bool    `json:"recordJobRef,omitempty"`
		RecordRangedDownload *string `json:"recordRangedDownload,omitempty"`
	}
	if err := json.Unmarshal(data, &stored); err != nil {
		return err
	}
	if stored.Record != nil {
		stored.fields.Record = &stored.Record.Record
	}
	if stored.RecordJobRef {
		if stored.Record == nil || stored.Job.ChildID == "" {
			return errors.New("invalid stored child assignment reference")
		}
		if stored.Record.Job != nil {
			return errors.New("stored child assignment reference also contains a job")
		}
		stored.fields.Record.Job = copyAssignment(stored.Job)
		if stored.RecordRangedDownload != nil {
			stored.fields.Record.Job.RangedDownload = *stored.RecordRangedDownload
		}
	} else if stored.RecordRangedDownload != nil {
		return errors.New("ranged-download value without a stored child assignment reference")
	} else if stored.Record != nil && stored.Record.Job != nil {
		if err := json.Unmarshal(stored.Record.Job, &stored.fields.Record.Job); err != nil {
			return err
		}
		stored.Record.Job = nil
	}
	*c = Child(stored.fields)
	return nil
}
