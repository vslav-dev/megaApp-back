package ingest

import (
	"os"
	"path/filepath"
	"testing"

	"megaapp-back/internal/config"
	"megaapp-back/internal/platform/rotatingfile"

	"github.com/vslav-dev/offload"
)

func TestOffloadSourcesListOnlyPublishedArchivesOfOffloadedSources(t *testing.T) {
	dataDir := t.TempDir()
	sources := []config.IngestSource{
		{Name: "telemetry", RotateBytes: 1 << 30, OffloadFolder: "disk:/backups/telemetry"},
		{Name: "kept", RotateBytes: 1 << 30},
	}
	archiveDir := rotatingfile.ArchiveDir(sourceDir(dataDir, "telemetry"))
	if err := os.MkdirAll(archiveDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.ndjson.zip", "b.ndjson.zip.tmp"} {
		if err := os.WriteFile(filepath.Join(archiveDir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	listed := OffloadSources(dataDir, sources)
	if len(listed) != 1 {
		t.Fatalf("sources = %d, want 1 (only the offloaded source)", len(listed))
	}
	groups, err := listed[0]()
	if err != nil {
		t.Fatal(err)
	}
	want := offload.File{Local: filepath.Join(archiveDir, "a.ndjson.zip"), Remote: "disk:/backups/telemetry"}
	if len(groups) != 1 || len(groups[0]) != 1 || groups[0][0] != want {
		t.Fatalf("groups = %+v, want only %+v", groups, want)
	}
}

func TestHandlerEnqueuesRotatedArchives(t *testing.T) {
	dataDir := t.TempDir()
	var enqueued []offload.File
	handler := NewHandler(dataDir, []config.IngestSource{
		{Name: "telemetry", RotateBytes: 1_000_000, OffloadFolder: "disk:/backups/telemetry"},
	}, nil, quietLogger(), func(files ...offload.File) { enqueued = append(enqueued, files...) }, nil)

	writer := handler.sources[0].writer
	line := make([]byte, 600_000)
	line[len(line)-1] = '\n'
	for range 2 {
		if err := writer.Append(line); err != nil {
			t.Fatal(err)
		}
	}
	if err := handler.Close(); err != nil {
		t.Fatal(err)
	}

	if len(enqueued) != 1 || enqueued[0].Remote != "disk:/backups/telemetry" || filepath.Ext(enqueued[0].Local) != ".zip" {
		t.Fatalf("enqueued = %+v, want the one rotated archive", enqueued)
	}
}
