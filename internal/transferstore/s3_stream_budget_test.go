package transferstore

import (
	"bytes"
	"testing"
)

// Check the actual defaults without allocating multi-gigabyte payloads.
func TestS3StreamDefaultBoundaries(t *testing.T) {
	s, err := NewS3(S3Config{Bucket: "fixture", AccessKey: "test", SecretKey: "test", Region: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const chunk = int64(8 << 20)
	for _, tc := range []struct {
		size, part int64
		workers    int
		resident   bool
	}{
		{1 << 30, chunk, 4, true},
		{10000 * chunk, chunk, 4, true},
		{10000*chunk + 1, chunk + 1, 3, true},
		{20000 * chunk, 2 * chunk, 2, true},
		{40000 * chunk, 4 * chunk, 1, true},
		{40000*chunk + 1, 4*chunk + 1, 4, false},
	} {
		part := s.multipartPartSize(tc.size, false)
		workers, limit := s.streamBudget(part)
		if part != tc.part || workers != tc.workers || (part <= limit) != tc.resident {
			t.Fatalf("size %d: part=%d workers=%d resident limit=%d", tc.size, part, workers, limit)
		}
	}
}

func TestS3StreamBudgetFitsWholeParts(t *testing.T) {
	for _, tc := range []struct {
		part, buffer, node int64
		workers, want      int
		resident           bool
	}{
		{8, 32, 256, 4, 4, true},
		{16, 32, 256, 4, 2, true},
		{12, 32, 0, 4, 2, true},
		{32, 32, 64, 4, 1, true},
		{16, 4, 64, 4, 4, false},
		{16, 32, 8, 4, 4, false},
		{65, 1024, 256, 4, 4, false},
		{8, 1, 256, 16, 4, false},
	} {
		s := &S3{partConcurrency: tc.workers, maxBufferedBytes: tc.buffer << 20}
		if tc.node > 0 {
			s.uploadMemory, _ = NewUploadMemoryBudget(tc.node << 20)
		}
		count, limit := s.streamBudget(tc.part << 20)
		if count != tc.want || (limit >= tc.part<<20) != tc.resident || limit*int64(count) > s.maxBufferedBytes || limit > maxMemoryPart {
			t.Fatalf("%+v: concurrency %d limit %d", tc, count, limit)
		}
	}
}

func TestS3StreamFitsBudgetWithoutSpoolingAndCanRetry(t *testing.T) {
	server := newProtocolS3(t)
	server.failFirstPart = true
	s := server.store(t)
	s.maxBufferedBytes = 2 * minPartSize
	s.partConcurrency = 4
	s.spoolDirectory = t.TempDir()
	registry := newMemoryRecovery()
	registry.rejectSpool = true
	if err := s.SetRecoveryRegistry(registry, "configured", registry); err != nil {
		t.Fatal(err)
	}
	body := bytes.Repeat([]byte("content!"), int(2*minPartSize/8)+1)
	result, err := s.Write(t.Context(), "stream", bytes.NewReader(body), WriteOptions{Size: int64(len(body))})
	if err != nil || !result.Committed {
		t.Fatal(err, result)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if !bytes.Equal(server.objects["stream"].data, body) || server.partAttempts[1] != 2 || registry.spoolRegistered != 0 {
		t.Fatal(server.partAttempts, registry.spoolRegistered)
	}
}
