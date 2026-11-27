package worker_test

import (
	"path/filepath"
	"testing"

	"heal-agent/internal/storage"
	"heal-agent/internal/worker"
)

func TestNewWorkerRejectsInvalidPRDeliveryMode(t *testing.T) {
	t.Parallel()

	store, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "worker.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})

	for _, tc := range []struct {
		name     string
		delivery string
		wantErr  bool
	}{
		{name: "empty defaults to commit", delivery: "", wantErr: false},
		{name: "explicit commit", delivery: "commit", wantErr: false},
		{name: "explicit draft_pr", delivery: "draft_pr", wantErr: false},
		{name: "invalid hyphenated typo", delivery: "draft-pr", wantErr: true},
		{name: "unknown mode", delivery: "auto_merge", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := worker.NewWorker(store, &fakeGitHub{}, fakeAgent{}, &fakeNotifier{}, tc.delivery)
			if (err != nil) != tc.wantErr {
				t.Fatalf("NewWorker(delivery=%q) err = %v, wantErr %v", tc.delivery, err, tc.wantErr)
			}
		})
	}
}
