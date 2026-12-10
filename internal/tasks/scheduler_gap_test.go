package tasks

import (
	"archive/zip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSchedulerBackupRetentionRestoreAndCleanupBranches(t *testing.T) {
	s, store, dir := newTestScheduler(t)
	ctx := context.Background()
	origDB := s.dbPath

	cfg, err := store.GetAppConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Backup.Interval = 0
	s.AdjustIntervals(cfg)
	s.mu.Lock()
	if s.tasks["backup"].interval != 7*24*time.Hour {
		t.Fatalf("interval = %s", s.tasks["backup"].interval)
	}
	s.mu.Unlock()

	cfg.Backup.Folder = ""
	cfg.Backup.Retention = 0
	cfg.Logging.HistoryCleanupDays = 0
	cfg.MediaManagement.RecycleBin = filepath.Join(dir, "missing-bin")
	if _, err := store.SaveAppConfig(cfg); err != nil {
		t.Fatal(err)
	}

	backupPath, err := s.backupDir()
	if err != nil || !strings.HasSuffix(backupPath, string(filepath.Separator)+"Backups") {
		t.Fatalf("backupDir = %q err=%v", backupPath, err)
	}

	s.mu.Lock()
	backupFn := s.tasks["backup"].fn
	histFn := s.tasks["historyCleanup"].fn
	healthFn := s.tasks["healthRefresh"].fn
	s.mu.Unlock()
	if err := healthFn(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := histFn(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := backupFn(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := s.runBackup(ctx); err != nil {
		t.Fatal(err)
	}

	s.dbPath = filepath.Join(dir, "absent.db")
	if _, err := s.CreateBackup(); err != nil {
		t.Fatal(err)
	}
	s.dbPath = origDB

	if err := s.enforceRetention(); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(backupPath, "old.zip")
	fresh := filepath.Join(backupPath, "fresh.zip")
	if err := os.WriteFile(old, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fresh, []byte("fresh"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backupPath, "note.txt"), []byte("skip"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(backupPath, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-72 * time.Hour)
	if err := os.Chtimes(old, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	if err := s.enforceRetention(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("retention 0 should keep old backups")
	}

	cfg, err = store.GetAppConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Backup.Retention = 1
	if _, err := store.SaveAppConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if err := s.enforceRetention(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old backup should be deleted")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("fresh backup should remain")
	}
	list, err := s.ListBackups()
	if err != nil || len(list) < 2 {
		t.Fatalf("ListBackups len=%d err=%v", len(list), err)
	}
	if !list[0].CreatedAt.After(list[len(list)-1].CreatedAt) && !list[0].CreatedAt.Equal(list[len(list)-1].CreatedAt) {
		t.Fatalf("expected newest-first backups: %+v", list)
	}

	for _, id := range []string{"", "a/b.zip", `a\b.zip`, "missing.zip"} {
		if _, err := s.BackupPath(id); err == nil {
			t.Fatalf("BackupPath(%q) expected error", id)
		}
	}
	if err := s.DeleteBackup("missing.zip"); err == nil {
		t.Fatal("expected delete error")
	}
	if err := s.RestoreBackup("missing.zip"); err == nil {
		t.Fatal("expected restore error")
	}
	if err := os.WriteFile(filepath.Join(backupPath, "notzip.zip"), []byte("not a zip"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.RestoreBackup("notzip.zip"); err == nil {
		t.Fatal("expected invalid zip error")
	}

	dbDir := filepath.Join(dir, "db-as-dir")
	if err := os.Mkdir(dbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	s.dbPath = dbDir
	writeTaskZip(t, filepath.Join(backupPath, "partial.zip"), []zipEntry{
		{name: "emptydir/"},
		{name: "notes.txt", body: []byte("skip")},
		{name: "config/nested/note.txt", body: []byte("hello")},
		{name: "replacearr.db", body: []byte("nope")},
	})
	if err := s.RestoreBackup("partial.zip"); err == nil {
		t.Fatal("expected restore create error")
	}
	body, err := os.ReadFile(filepath.Join(dir, "nested", "note.txt"))
	if err != nil || string(body) != "hello" {
		t.Fatalf("config restore = %q err=%v", body, err)
	}

	if err := os.WriteFile(filepath.Join(dir, "blocked"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeTaskZip(t, filepath.Join(backupPath, "mkdir.zip"), []zipEntry{
		{name: "config/blocked/file.txt", body: []byte("no")},
	})
	if err := s.RestoreBackup("mkdir.zip"); err == nil {
		t.Fatal("expected restore mkdir error")
	}
	s.dbPath = origDB

	if err := s.runRecycleCleanup(ctx, false); err != nil {
		t.Fatal(err)
	}
	binFile := filepath.Join(dir, "bin-file")
	if err := os.WriteFile(binFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = store.GetAppConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.MediaManagement.RecycleBin = binFile
	if _, err := store.SaveAppConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if err := s.runRecycleCleanup(ctx, true); err == nil {
		t.Fatal("expected recycle read error")
	}

	ran := make(chan struct{}, 1)
	s.Register("dueNow", "Due", time.Hour, func(context.Context, bool) error {
		ran <- struct{}{}
		return errors.New("due failed")
	})
	s.Register("boom", "Boom", time.Hour, func(context.Context, bool) error {
		return errors.New("boom")
	})
	s.execute(ctx, "missing-task", false)
	s.execute(ctx, "boom", true)
	s.mu.Lock()
	if s.tasks["boom"].info.Status != "failed" {
		t.Fatalf("boom status %s", s.tasks["boom"].info.Status)
	}
	s.tasks["healthRefresh"].running = true
	s.tasks["backup"].info.NextRunAt = nil
	past := time.Now().Add(-time.Second)
	s.tasks["dueNow"].info.NextRunAt = &past
	s.mu.Unlock()
	s.execute(ctx, "healthRefresh", false)
	s.tick(ctx)
	select {
	case <-ran:
	case <-time.After(2 * time.Second):
		t.Fatal("due task was not started")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.mu.Lock()
		running := s.tasks["dueNow"].running
		status := s.tasks["dueNow"].info.Status
		s.mu.Unlock()
		if !running && status == "failed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("due status %s running %v", status, running)
		}
		time.Sleep(5 * time.Millisecond)
	}

	runCtx, cancel := context.WithCancel(context.Background())
	runDone := make(chan struct{})
	go func() {
		s.Run(runCtx)
		close(runDone)
	}()
	time.Sleep(6 * time.Second)
	cancel()
	select {
	case <-runDone:
	case <-time.After(2 * time.Second):
		t.Fatal("scheduler did not stop")
	}
	s.mu.Lock()
	s.tasks["healthRefresh"].running = false
	s.mu.Unlock()

	blocker := filepath.Join(dir, "not-a-directory")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = store.GetAppConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Backup.Folder = filepath.Join(blocker, "Backups")
	if _, err := store.SaveAppConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := s.backupDir(); err == nil {
		t.Fatal("expected mkdir error")
	}
	if _, err := s.CreateBackup(); err == nil {
		t.Fatal("expected create backup error")
	}
	if _, err := s.ListBackups(); err == nil {
		t.Fatal("expected list error")
	}
	if _, err := s.BackupPath("file.zip"); err == nil {
		t.Fatal("expected backup path error")
	}

	if os.Geteuid() != 0 {
		cfg.Backup.Folder = backupPath
		if _, err := store.SaveAppConfig(cfg); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(backupPath, 0o555); err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateBackup(); err == nil {
			_ = os.Chmod(backupPath, 0o755)
			t.Fatal("expected backup file create error")
		}
		if err := os.Chmod(backupPath, 0o755); err != nil {
			t.Fatal(err)
		}

		locked := filepath.Join(dir, "locked-backups")
		if err := os.Mkdir(locked, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
		cfg.Backup.Folder = locked
		if _, err := store.SaveAppConfig(cfg); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(locked, 0); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ListBackups(); err == nil {
			t.Fatal("expected unreadable backup dir error")
		}
	}

	s2, store2, _ := newTestScheduler(t)
	if err := store2.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.backupDir(); err == nil {
		t.Fatal("expected closed store backupDir error")
	}
	if _, err := s2.CreateBackup(); err == nil {
		t.Fatal("expected closed store create error")
	}
	if _, err := s2.ListBackups(); err == nil {
		t.Fatal("expected closed store list error")
	}
	if _, err := s2.BackupPath("file.zip"); err == nil {
		t.Fatal("expected closed store path error")
	}
	if err := s2.DeleteBackup("file.zip"); err == nil {
		t.Fatal("expected closed store delete error")
	}
	if err := s2.RestoreBackup("file.zip"); err == nil {
		t.Fatal("expected closed store restore error")
	}
	if err := s2.enforceRetention(); err == nil {
		t.Fatal("expected closed store retention error")
	}
	if err := s2.runHistoryCleanup(ctx); err == nil {
		t.Fatal("expected closed store history error")
	}
	if err := s2.runRecycleCleanup(ctx, false); err == nil {
		t.Fatal("expected closed store recycle error")
	}
}

type zipEntry struct {
	name string
	body []byte
}

func writeTaskZip(t *testing.T, path string, entries []zipEntry) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, e := range entries {
		w, err := zw.Create(e.name)
		if err != nil {
			t.Fatal(err)
		}
		if len(e.body) > 0 {
			if _, err := w.Write(e.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}
