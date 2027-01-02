package storage

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type archiveEntry struct {
	name     string
	body     string
	typeflag byte
}

func buildArchive(t *testing.T, entries []archiveEntry) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		flag := e.typeflag
		if flag == 0 {
			flag = tar.TypeReg
		}
		hdr := &tar.Header{Name: e.name, Mode: 0o600, Typeflag: flag}
		if flag == tar.TypeReg {
			hdr.Size = int64(len(e.body))
		}
		if flag == tar.TypeSymlink {
			hdr.Linkname = e.body
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if flag == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func TestStageRestoreAcceptsSQLiteBackup(t *testing.T) {
	dataDir := t.TempDir()
	archive := buildArchive(t, []archiveEntry{
		{name: "bootimus.db", body: "new-db"},
		{name: "bootloaders/", typeflag: tar.TypeDir},
		{name: "bootloaders/custom/ipxe.efi", body: "efi"},
	})
	summary, err := StageRestore(dataDir, archive)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Database != "sqlite" || summary.FileCount != 2 {
		t.Fatalf("unexpected summary %+v", summary)
	}
	pending, err := PendingRestore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if pending.Database != "sqlite" {
		t.Fatalf("pending summary %+v", pending)
	}
	if _, err := os.Stat(filepath.Join(dataDir, ".restore-pending", "bootloaders", "custom", "ipxe.efi")); err != nil {
		t.Fatal(err)
	}
}

func TestStageRestoreRejectsBadArchives(t *testing.T) {
	cases := map[string]struct {
		entries []archiveEntry
		want    string
	}{
		"no database": {
			entries: []archiveEntry{{name: "bootloaders/x", body: "x"}},
			want:    "does not contain bootimus.db",
		},
		"traversal": {
			entries: []archiveEntry{{name: "bootimus.db", body: "db"}, {name: "../etc/passwd", body: "x"}},
			want:    "unsafe path",
		},
		"absolute": {
			entries: []archiveEntry{{name: "/bootimus.db", body: "db"}},
			want:    "absolute path",
		},
		"symlink": {
			entries: []archiveEntry{{name: "bootimus.db", body: "db"}, {name: "link", body: "/etc", typeflag: tar.TypeSymlink}},
			want:    "unsupported entry",
		},
		"nested database only": {
			entries: []archiveEntry{{name: "sub/bootimus.db", body: "db"}},
			want:    "does not contain bootimus.db",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dataDir := t.TempDir()
			_, err := StageRestore(dataDir, buildArchive(t, tc.entries))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want error containing %q, got %v", tc.want, err)
			}
			if _, err := PendingRestore(dataDir); !errors.Is(err, ErrNoPendingRestore) {
				t.Fatalf("rejected archive left a pending restore: %v", err)
			}
			entries, _ := os.ReadDir(dataDir)
			if len(entries) != 0 {
				t.Fatalf("rejected archive left files behind: %v", entries)
			}
		})
	}
}

func TestStageRestoreRejectsNonGzip(t *testing.T) {
	_, err := StageRestore(t.TempDir(), strings.NewReader("not an archive"))
	if err == nil || !strings.Contains(err.Error(), "gzip") {
		t.Fatalf("want gzip error, got %v", err)
	}
}

func TestApplyPendingRestoreSQLite(t *testing.T) {
	dataDir := t.TempDir()
	mustWrite := func(rel, body string) {
		t.Helper()
		path := filepath.Join(dataDir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("bootimus.db", "old-db")
	mustWrite("bootimus.db-wal", "wal")
	mustWrite("bootimus.db.pre-restore", "ancient")
	mustWrite("files/keep.txt", "keep")
	mustWrite("files/replace.txt", "old")

	archive := buildArchive(t, []archiveEntry{
		{name: "./bootimus.db", body: "new-db"},
		{name: "files/replace.txt", body: "new"},
		{name: "bootloaders/custom/ipxe.efi", body: "efi"},
	})
	if _, err := StageRestore(dataDir, archive); err != nil {
		t.Fatal(err)
	}

	summary, err := ApplyPendingRestore(dataDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Database != "sqlite" {
		t.Fatalf("summary %+v", summary)
	}
	read := func(rel string) string {
		t.Helper()
		body, err := os.ReadFile(filepath.Join(dataDir, rel))
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	if got := read("bootimus.db"); got != "new-db" {
		t.Fatalf("database not replaced: %q", got)
	}
	if got := read("bootimus.db.pre-restore"); got != "old-db" {
		t.Fatalf("previous database not kept: %q", got)
	}
	if got := read("files/replace.txt"); got != "new" {
		t.Fatalf("file not replaced: %q", got)
	}
	if got := read("files/keep.txt"); got != "keep" {
		t.Fatalf("unrelated file touched: %q", got)
	}
	if got := read("bootloaders/custom/ipxe.efi"); got != "efi" {
		t.Fatalf("new file missing: %q", got)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "bootimus.db-wal")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("wal file not removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, ".restore-pending")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staging directory not removed: %v", err)
	}
	if _, err := ApplyPendingRestore(dataDir, nil); !errors.Is(err, ErrNoPendingRestore) {
		t.Fatalf("second apply: %v", err)
	}
}

func TestApplyPendingRestoreRefusesMismatchedDatabase(t *testing.T) {
	dataDir := t.TempDir()
	if _, err := StageRestore(dataDir, buildArchive(t, []archiveEntry{{name: "bootimus.sql", body: "SET lock_timeout = 0;"}})); err != nil {
		t.Fatal(err)
	}
	_, err := ApplyPendingRestore(dataDir, nil)
	if err == nil || !strings.Contains(err.Error(), "PostgreSQL dump") {
		t.Fatalf("want mismatch error, got %v", err)
	}
	if _, err := PendingRestore(dataDir); err != nil {
		t.Fatalf("failed apply should leave the staging directory: %v", err)
	}
	if err := CancelRestore(dataDir); err != nil {
		t.Fatal(err)
	}
	if _, err := PendingRestore(dataDir); !errors.Is(err, ErrNoPendingRestore) {
		t.Fatalf("cancel left a pending restore: %v", err)
	}
}

func TestKeepDumpLineDropsNewerServerSettings(t *testing.T) {
	cases := map[string]bool{
		"SET transaction_timeout = 0;":           false,
		"SET statement_timeout = 0;":             true,
		"SET client_encoding = 'UTF8';":          true,
		"CREATE TABLE clients (id bigint);":      true,
		"INSERT INTO settings VALUES ('SET x');": true,
	}
	for line, want := range cases {
		if got := keepDumpLine(line); got != want {
			t.Errorf("keepDumpLine(%q) = %v, want %v", line, got, want)
		}
	}
	var out strings.Builder
	if err := filterDump(&out, strings.NewReader("SET transaction_timeout = 0;\nSET lock_timeout = 0;\n")); err != nil {
		t.Fatal(err)
	}
	if out.String() != "SET lock_timeout = 0;\n" {
		t.Fatalf("filtered dump = %q", out.String())
	}
}

func TestFailRestoreMovesStagingAsideAndRecordsError(t *testing.T) {
	dataDir := t.TempDir()
	if _, err := StageRestore(dataDir, buildArchive(t, []archiveEntry{{name: "bootimus.db", body: "new-db"}})); err != nil {
		t.Fatal(err)
	}
	moved, err := FailRestore(dataDir, errors.New("psql exploded"))
	if err != nil {
		t.Fatal(err)
	}
	if moved != filepath.Join(dataDir, restoreFailedDir) {
		t.Fatalf("moved to %q", moved)
	}
	if _, err := PendingRestore(dataDir); !errors.Is(err, ErrNoPendingRestore) {
		t.Fatalf("pending restore should be gone, got %v", err)
	}
	failure, err := LastRestoreFailure(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if failure.Error != "psql exploded" || failure.FailedAt == nil || failure.Database != "sqlite" {
		t.Fatalf("failure summary = %+v", failure)
	}
	if err := ClearRestoreFailure(dataDir); err != nil {
		t.Fatal(err)
	}
	if _, err := LastRestoreFailure(dataDir); !errors.Is(err, ErrNoPendingRestore) {
		t.Fatalf("failure should be cleared, got %v", err)
	}
}

func TestApplyPendingRestorePutsBootloadersInConfiguredDir(t *testing.T) {
	dataDir := t.TempDir()
	bootloadersDir := filepath.Join(t.TempDir(), "loaders")
	if err := os.WriteFile(filepath.Join(dataDir, "bootimus.db"), []byte("old-db"), 0o600); err != nil {
		t.Fatal(err)
	}

	archive := buildArchive(t, []archiveEntry{
		{name: "bootimus.db", body: "new-db"},
		{name: "bootloaders/", typeflag: tar.TypeDir},
		{name: "bootloaders/custom/ipxe.efi", body: "efi"},
		{name: "bootloaders-notes/readme.txt", body: "notes"},
		{name: "files/keep.txt", body: "keep"},
	})
	if _, err := StageRestore(dataDir, archive); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyPendingRestoreWithLayout(dataDir, bootloadersDir, nil); err != nil {
		t.Fatal(err)
	}

	for path, want := range map[string]string{
		filepath.Join(bootloadersDir, "custom", "ipxe.efi"):       "efi",
		filepath.Join(dataDir, "bootloaders-notes", "readme.txt"): "notes",
		filepath.Join(dataDir, "files", "keep.txt"):               "keep",
	} {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(body) != want {
			t.Errorf("%s = %q, want %q", path, body, want)
		}
	}
	if _, err := os.Stat(filepath.Join(dataDir, "bootloaders")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("bootloaders were also restored into the data directory: %v", err)
	}
}

func TestDumpCheckRefusesCommands(t *testing.T) {
	const good = "\\restrict abc123\n" +
		"SET client_encoding = 'UTF8';\n" +
		"SELECT pg_catalog.set_config('search_path', '', false);\n" +
		"DROP TABLE IF EXISTS public.clients;\n" +
		"CREATE TABLE public.clients (\n    id bigint NOT NULL,\n    name text DEFAULT 'it''s; \"fine\"'::text -- note\n);\n" +
		"COPY public.clients (id, name) FROM stdin;\n1\t\\\\! not a command; SELECT $x$\n\\.\n" +
		"ALTER TABLE ONLY public.clients\n    ADD CONSTRAINT clients_pkey PRIMARY KEY (id);\n" +
		"\\unrestrict abc123\n"
	var out bytes.Buffer
	if err := filterDump(&out, strings.NewReader(good)); err != nil {
		t.Fatalf("a normal dump was refused: %v", err)
	}
	if strings.Contains(out.String(), "restrict") || !strings.Contains(out.String(), "not a command") {
		t.Fatalf("filtered dump = %q", out.String())
	}
	bad := map[string]string{
		"shell":               "\\! touch /tmp/x\n",
		"shell after text":    "SET a = 1; \\! touch /tmp/x\n",
		"inside a statement":  "SET a = \\! touch /tmp/x\n;\n",
		"after the data":      "COPY public.t (a) FROM stdin;\n1\n\\.\n\\! id\n",
		"after windows data":  "COPY public.t (a) FROM stdin;\n1\n\\.\r\n\\! id\n",
		"copy in a string":    "SET a = '\nCOPY public.t (a) FROM stdin;\n'; \\! id\n\\.\n",
		"copy in a name":      "ALTER TABLE \"\nCOPY public.t (a) FROM stdin;\n\"; \\! id\n\\.\n",
		"copy from a program": "COPY public.t (a) FROM PROGRAM 'id';\n",
		"copy from a file":    "COPY public.t (a) FROM '/etc/passwd';\n",
		"function":            "CREATE FUNCTION f() RETURNS int LANGUAGE sql AS 'select 1';\n",
		"block":               "DO $$ BEGIN END $$;\n",
		"read a file":         "CREATE TABLE t (a text DEFAULT pg_read_file('/etc/passwd'));\n",
		"quoted function":     "CREATE TABLE t (a text DEFAULT \"pg_read_file\"('/etc/passwd'));\n",
		"table from a query":  "CREATE TABLE t AS SELECT 1;\n",
		"comment":             "/* ' */ SET a = 1;\n",
		"role":                "ALTER ROLE bootimus SUPERUSER;\n",
		"unfinished":          "CREATE TABLE t (a text\n",
		"unfinished data":     "COPY public.t (a) FROM stdin;\n1\n",
	}
	for name, dump := range bad {
		if err := filterDump(io.Discard, strings.NewReader(dump)); !errors.Is(err, ErrUnsafeDump) {
			t.Errorf("%s: error = %v, want a refusal", name, err)
		}
	}
}
