package sqlstore

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fixtureProject = "a0b1c2d3-0123-4567-89ab-0123456789ab"

var fixtureDirectory = "dir-" + strings.Repeat("a", 64)

func TestMoeDatabaseRoutes(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	db := New(dir)
	call := func(key, op, query string) any {
		t.Helper()
		value, err := db.Call(ctx, key, op, query, "[]")
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	keys := []string{fixtureProject, "workspace:" + fixtureProject, "workspace:" + fixtureDirectory}
	wantDirectories := []string{fixtureProject, filepath.Join("projects", fixtureProject), filepath.Join("directories", fixtureDirectory)}
	for i, key := range keys {
		if call(key, "exists", "") != false || call(key, "openExisting", "") != false {
			t.Fatalf("missing store %s reported present", key)
		}
		path := filepath.Join(dir, wantDirectories[i], "agent.sqlite")
		if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
			t.Fatalf("lookup touched filesystem: %v", err)
		}
		call(key, "open", "")
		t.Cleanup(func() { _, _ = db.Call(ctx, key, "close", "", "[]") })
		call(key, "run", fmt.Sprintf("CREATE TABLE fixture (n INT); INSERT INTO fixture VALUES (%d)", i))
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	for i, key := range keys {
		got := call(key, "query", "SELECT n FROM fixture").([]map[string]any)
		if len(got) != 1 || got[0]["n"] != int64(i) {
			t.Fatalf("aliased store %s: %v", key, got)
		}
	}
	for _, key := range []string{"../outside", "workspace:../outside", "workspace:test", "workspace:" + strings.ToUpper(fixtureProject)} {
		if _, err := db.Call(ctx, key, "open", "", "[]"); err == nil {
			t.Errorf("accepted invalid key %q", key)
		}
	}
}

func TestMoeDatabaseReadOnly(t *testing.T) {
	ctx := context.Background()
	db := New(t.TempDir())
	store := "workspace:" + fixtureDirectory
	call := func(op, statement string) any {
		t.Helper()
		value, err := db.Call(ctx, store, op, statement, "[]")
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	if call("openReadOnly", "") != false {
		t.Fatal("read-only open created a missing store")
	}
	call("open", "")
	t.Cleanup(func() { _, _ = db.Call(ctx, store, "close", "", "[]") })
	call("run", "PRAGMA journal_mode=DELETE; CREATE TABLE fixture (n INT);")
	call("close", "")
	if call("openReadOnly", "") != true {
		t.Fatal("read-only open did not find the store")
	}
	rows := call("query", "PRAGMA journal_mode").([]map[string]any)
	if len(rows) != 1 || rows[0]["journal_mode"] != "delete" {
		t.Fatalf("read-only open changed journal mode: %v", rows)
	}
	if _, err := db.Call(ctx, store, "run", "INSERT INTO fixture VALUES (1)", "[]"); err == nil {
		t.Fatal("read-only connection accepted a write")
	}
}
