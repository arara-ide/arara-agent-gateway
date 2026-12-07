package store

import (
	"context"
	"testing"
)

func TestPreviewLockIsExclusiveAndReleasedOnClose(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	first, err := LockPreviews(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if other, err := LockPreviews(ctx, dir); err == nil {
		other.Close()
		t.Fatal("concurrent gateway acquired the same preview namespace")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := LockPreviews(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	next.Close()
}
