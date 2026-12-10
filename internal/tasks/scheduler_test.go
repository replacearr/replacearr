package tasks

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/replacearr/replacearr/internal/db"
	"github.com/replacearr/replacearr/internal/domain"
)

func newTestScheduler(t *testing.T) (*Scheduler, *db.Store, string) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "replacearr.db")
	store, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return New(store, dir, dbPath), store, dir
}

func TestSchedulerRegisterListRunNowAndAdjustIntervals(t *testing.T) {
	s, _, _ := newTestScheduler(t)

	doneCh := make(chan struct{}, 1)
	var ran atomic.Int32
	s.Register("CustomTask", "Custom Task", time.Hour, func(ctx context.Context, manual bool) error {
		ran.Add(1)
		select {
		case doneCh <- struct{}{}:
		default:
		}
		return nil
	})

	list := s.List()
	if len(list) == 0 {
		t.Fatal("expected registered tasks")
	}

	if err := s.RunNow("CustomTask"); err != nil {
		t.Fatalf("RunNow CustomTask: %v", err)
	}
	select {
	case <-doneCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for CustomTask")
	}
	if ran.Load() != 1 {
		t.Fatalf("expected task to run once, got %d", ran.Load())
	}

	if err := s.RunNow("NonExistentTask"); err == nil {
		t.Fatal("expected error for unknown task")
	}

	cfg := domain.DefaultAppConfig()
	cfg.Backup.Interval = 3
	cfg.Logging.HistoryCleanupDays = 14
	s.AdjustIntervals(cfg)

	// Run history cleanup directly
	if err := s.runHistoryCleanup(context.Background()); err != nil {
		t.Fatalf("runHistoryCleanup: %v", err)
	}

	// Start and immediately cancel Run loop
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		s.Run(ctx)
		close(done)
	}()
	cancel()
	<-done
}

func TestSchedulerBackupsLifecycle(t *testing.T) {
	s, _, _ := newTestScheduler(t)

	// Create backup
	bk, err := s.CreateBackup()
	if err != nil {
		t.Fatalf("CreateBackup: %v", err)
	}
	if bk.Name == "" || bk.Size == 0 {
		t.Fatalf("unexpected backup: %+v", bk)
	}

	// List backups
	list, err := s.ListBackups()
	if err != nil || len(list) == 0 {
		t.Fatalf("ListBackups: %v len=%d", err, len(list))
	}

	// BackupPath valid & traversal rejected
	p, err := s.BackupPath(bk.Name)
	if err != nil || p == "" {
		t.Fatalf("BackupPath: %v", err)
	}
	if _, err := s.BackupPath("../evil.zip"); err == nil {
		t.Fatal("expected error for path traversal")
	}

	// Retention enforcement
	if err := s.enforceRetention(); err != nil {
		t.Fatalf("enforceRetention: %v", err)
	}

	// Restore backup
	if err := s.RestoreBackup(bk.Name); err != nil {
		t.Fatalf("RestoreBackup: %v", err)
	}

	// Delete backup
	if err := s.DeleteBackup(bk.Name); err != nil {
		t.Fatalf("DeleteBackup: %v", err)
	}
}
