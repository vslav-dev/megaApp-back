package ingest

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"megaapp-back/internal/auth"
	"megaapp-back/internal/config"
	"megaapp-back/internal/httpx/legacy"
	"megaapp-back/internal/platform/rotatingfile"

	"github.com/go-chi/chi/v5"
	"github.com/vslav-dev/offload"
)

const (
	routePrefix    = "/api/ingest/"
	keyHeader      = "X-Ingest-Key"
	clientIDHeader = "X-Client-ID"
	dirName        = "ingest"
)

type Handler struct {
	logger    *slog.Logger
	keyHashes [][sha256.Size]byte
	sources   []*source
	onStored  func(source, stream string)
}

type source struct {
	name   string
	writer *rotatingfile.Writer
}

// NewHandler serves the configured sources. enqueue (optional) gets every published archive of a source
// that has an offload folder, for moving it to the backup storage. onStored (optional) is called once for
// every event written to a source's file.
func NewHandler(dataDir string, sources []config.IngestSource, keys []string, logger *slog.Logger, enqueue func(...offload.File), onStored func(source, stream string)) *Handler {
	handler := &Handler{logger: logger, onStored: onStored}
	for _, key := range keys {
		handler.keyHashes = append(handler.keyHashes, sha256.Sum256([]byte(key)))
	}
	for _, configured := range sources {
		dir := sourceDir(dataDir, configured.Name)
		var onArchived func(string)
		if enqueue != nil && configured.OffloadFolder != "" {
			folder := configured.OffloadFolder
			onArchived = func(zipPath string) { enqueue(offload.File{Local: zipPath, Remote: folder}) }
		}
		handler.sources = append(handler.sources, &source{
			name:   configured.Name,
			writer: rotatingfile.New(dir, configured.Name, configured.RotateBytes, onArchived),
		})
		logger.Info("ingest_source_configured", "source", configured.Name, "rotateBytes", configured.RotateBytes, "dir", dir, "offloadFolder", configured.OffloadFolder)
	}
	return handler
}

// OffloadSources lists the published archives of every source that has an offload folder,
// so archives missed by a restart or an outage are moved too.
func OffloadSources(dataDir string, sources []config.IngestSource) []offload.Source {
	var result []offload.Source
	for _, configured := range sources {
		if configured.OffloadFolder == "" {
			continue
		}
		archiveDir := rotatingfile.ArchiveDir(sourceDir(dataDir, configured.Name))
		result = append(result, offload.Dir(archiveDir, isPublishedArchive, configured.OffloadFolder, false))
	}
	return result
}

func sourceDir(dataDir, name string) string {
	return filepath.Join(dataDir, dirName, name)
}

// isPublishedArchive accepts finished archives; ones still being written end in ".zip.tmp".
func isPublishedArchive(name string) bool {
	return strings.HasSuffix(name, ".zip")
}

func RegisterRoutes(router chi.Router, authService *auth.Service, handler *Handler) {
	for _, configured := range handler.sources {
		router.Route(routePrefix+configured.name, func(r chi.Router) {
			r.Use(handler.keyOrSession(authService))
			r.Post("/", handler.post(configured))
		})
	}
}

func (h *Handler) Close() error {
	var errs []error
	for _, configured := range h.sources {
		errs = append(errs, configured.writer.Close())
	}
	return errors.Join(errs...)
}

func (h *Handler) acceptsKey(candidate string) bool {
	sum := sha256.Sum256([]byte(candidate))
	matched := 0
	for _, hash := range h.keyHashes {
		matched |= subtle.ConstantTimeCompare(sum[:], hash[:])
	}
	return matched == 1
}

func (h *Handler) keyOrSession(authService *auth.Service) func(http.Handler) http.Handler {
	session := auth.Middleware(authService)
	return func(next http.Handler) http.Handler {
		viaSession := session(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if h.acceptsKey(r.Header.Get(keyHeader)) {
				next.ServeHTTP(w, r)
				return
			}
			viaSession.ServeHTTP(w, r)
		})
	}
}

func (h *Handler) post(s *source) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var user *int64
		if identity, ok := auth.IdentityFromContext(r.Context()); ok {
			user = &identity.UserID
		}

		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBytes))
		if err != nil {
			if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
				legacy.WriteDetail(w, http.StatusRequestEntityTooLarge, "Request too large")
				return
			}
			legacy.WriteDetail(w, http.StatusBadRequest, "Invalid request body")
			return
		}

		var batch request
		if err := json.Unmarshal(body, &batch); err != nil {
			legacy.WriteDetail(w, http.StatusBadRequest, "Invalid request body")
			return
		}
		if len(batch.Events) == 0 || len(batch.Events) > maxBatchEvents || batch.Dropped < 0 {
			legacy.WriteDetail(w, http.StatusBadRequest, "Invalid events batch")
			return
		}

		client := r.Header.Get(clientIDHeader)
		if !clientIDPattern.MatchString(client) {
			client = ""
		}

		lines, storedStreams, rejected := encodeBatch(batch.Events, batch.Dropped, origin{
			source:     s.name,
			client:     client,
			user:       user,
			receivedAt: time.Now(),
		})
		if len(rejected) > 0 {
			h.logger.Warn("ingest_events_rejected", "source", s.name, "rejected", len(rejected), "firstCode", rejected[0].Code)
		}

		if len(storedStreams) > 0 {
			if err := s.writer.Append(lines); err != nil {
				h.logger.Error("ingest_store_failed", "source", s.name, "error", err)
				legacy.WriteDetail(w, http.StatusInternalServerError, "Failed to store events")
				return
			}
		}
		if h.onStored != nil {
			for _, stream := range storedStreams {
				h.onStored(s.name, stream)
			}
		}

		legacy.WriteJSON(w, http.StatusOK, response{Received: len(batch.Events), Stored: len(storedStreams), Rejected: rejected})
	}
}
