package postgres

import (
	"context"
	"os"
	"testing"

	"github.com/xiron-runtime/xiron/runtime/internal/storage"
	"github.com/xiron-runtime/xiron/runtime/internal/storage/storagetest"
)

func TestContract(t *testing.T) {
	dsn := os.Getenv("XIRON_TEST_POSTGRES_DSN")
	if dsn == "" {
		dsn = os.Getenv("XIRON_DATABASE_URL")
	}
	if dsn == "" {
		t.Skipf("postgres DSN not set (XIRON_TEST_POSTGRES_DSN or XIRON_DATABASE_URL); skipping contract tests")
	}
	open := func(t *testing.T) storage.Store {
		t.Helper()
		ctx := context.Background()
		store, err := New(ctx, storage.Config{DSN: dsn})
		if err != nil {
			t.Fatalf("open postgres: %v", err)
		}
		t.Cleanup(func() {
			_ = store.Close()
		})
		return store
	}
	storagetest.Run(t, open)
	storagetest.RunTimerContract(t, open)
}
