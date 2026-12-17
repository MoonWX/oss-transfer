package master

import (
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/task"
)

func batchTestScope(id int64, token, rule, bucket string) callbackScope {
	return callbackScope{task.CallbackTarget{TaskID: id, Token: token, Provider: "jdcloud", RuleID: rule}, bucket}
}

func TestCallbackBatchWaitsForDurableDecision(t *testing.T) {
	for _, failure := range []error{nil, task.ErrCallback, task.ErrEventCapacity, errors.New("write failed")} {
		synctest.Test(t, func(t *testing.T) {
			var b callbackBatches
			key := batchTestScope(1, "url", "rule", "bucket")
			const n = 32
			arrived := make(chan int, n)
			release := make(chan struct{})
			done := make(chan error, n)
			for range n {
				go func() {
					done <- b.enqueue(key, []task.Notification{{Bucket: "bucket", Key: "object"}}, func(events []task.Notification) error {
						arrived <- len(events)
						<-release
						return failure
					})
				}()
			}
			count := <-arrived
			synctest.Wait()
			if count != n || len(done) != 0 || len(arrived) != 0 {
				t.Fatal("commit must include all requests before any response", count, len(done))
			}
			close(release)
			for range n {
				if err := <-done; err != failure {
					t.Fatal("wrong commit decision", err)
				}
			}
			if len(b.pending) != 0 {
				t.Fatal("kept secret after commit")
			}
		})
	}
}

func TestCallbackBatchScopeAndBound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var b callbackBatches
		keys := []callbackScope{batchTestScope(1, "url", "rule", "bucket"), batchTestScope(2, "url", "rule", "bucket"), batchTestScope(1, "rotated", "rule", "bucket"), batchTestScope(1, "url", "other", "bucket"), batchTestScope(1, "url", "rule", "wrong"), {task.CallbackTarget{TaskID: 1, Token: "url", Provider: "aws", RuleID: "rule"}, "bucket"}, {task.CallbackTarget{DraftID: "a", Token: "url", Provider: "jdcloud", RuleID: "rule"}, "bucket"}, {task.CallbackTarget{DraftID: "b", Token: "url", Provider: "jdcloud", RuleID: "rule"}, "bucket"}}
		var total atomic.Int32
		done := make(chan error, 3*len(keys))
		for _, k := range keys {
			for range 3 {
				go func() {
					chunk := make([]task.Notification, changes.MaxBatch/2)
					for i := range chunk {
						chunk[i] = task.Notification{Bucket: k.bucket, Key: k.Token + k.RuleID}
					}
					done <- b.enqueue(k, chunk, func(batch []task.Notification) error {
						total.Add(1)
						if len(batch) > changes.MaxBatch {
							return errors.New("batch too large")
						}
						for _, e := range batch {
							if e.Bucket != k.bucket || e.Key != k.Token+k.RuleID {
								return errors.New("scope mismatch")
							}
						}
						return nil
					})
				}()
			}
		}
		for range 3 * len(keys) {
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
		if total.Load() != int32(2*len(keys)) || len(b.pending) != 0 {
			t.Fatal(total.Load())
		}
	})
}

func TestCallbackBatchArrivalDuringCommitStartsAnotherWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var b callbackBatches
		k := batchTestScope(1, "url", "rule", "bucket")
		started, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
		go func() {
			done <- b.enqueue(k, []task.Notification{{Key: "first"}}, func(events []task.Notification) error {
				close(started)
				<-release
				if len(events) != 1 {
					return errors.New("sealed batch changed")
				}
				return task.ErrCallback
			})
		}()
		<-started
		if e := b.enqueue(k, []task.Notification{{Key: "second"}}, func(events []task.Notification) error {
			if len(events) != 1 || events[0].Key != "second" {
				return errors.New("wrong work")
			}
			return nil
		}); e != nil {
			t.Fatal(e)
		}
		close(release)
		if err := <-done; err != task.ErrCallback {
			t.Fatal(err)
		}
	})
}

// The synthetic clock runs the leader and every follower before advancing.
// Count HTTP requests, not objects within the same POST. A full batch has
// no reason to wait for a second window.
func TestCallbackBatchCollectionWindows(t *testing.T) {
	for _, tc := range []struct {
		name    string
		lengths []int
		burst   bool
	}{
		{"one large POST", []int{16}, false},
		{"two senders", []int{1, 2}, false},
		{"concurrent senders", []int{1, 1, 1}, true},
		{"full", []int{1, 2, changes.MaxBatch - 3}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var queues callbackBatches
				k := batchTestScope(1, "url", "rule", "bucket")
				commits := make(chan int, len(tc.lengths)+1)
				replies := make(chan error, len(tc.lengths)+1)
				sum, posts := 0, 0
				submit := func(n int) {
					sum += n
					posts++
					go func() {
						replies <- queues.enqueue(k, make([]task.Notification, n), func(batch []task.Notification) error {
							commits <- len(batch)
							return nil
						})
					}()
				}
				for _, n := range tc.lengths {
					submit(n)
				}
				synctest.Wait()
				time.Sleep(callbackJoinWindow)
				synctest.Wait()
				if tc.burst {
					if len(commits) != 0 {
						t.Fatal("burst ended before collecting later senders")
					}
					// An arrival during the second window joins this write and cannot extend it.
					time.Sleep(callbackBurstWindow / 2)
					submit(1)
					synctest.Wait()
					time.Sleep(callbackBurstWindow / 2)
					synctest.Wait()
				}
				if len(commits) != 1 || len(replies) != posts {
					t.Fatal("did not seal on the expected virtual tick", len(commits), len(replies))
				}
				if got := <-commits; got != sum {
					t.Fatal("lost request", got, sum)
				}
				close(replies)
				for err := range replies {
					if err != nil {
						t.Fatal(err)
					}
				}
			})
		})
	}
}
