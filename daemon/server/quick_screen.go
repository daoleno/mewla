package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/atomicfile"
	"github.com/daoleno/mewla/daemon/attachment"
	"github.com/daoleno/mewla/daemon/clientaddr"
	"github.com/daoleno/mewla/daemon/screen"
)

// QuickScreen is Screen in Quick Chat (Settings → Labs, a Mac's own app): Quick Chat reads the window the person
// opened it over, and Brain may act on their screen where they see it.
type QuickScreen interface {
	Enabled() bool
	SetEnabled(enabled bool) (bool, error)
	// Read is one glance at the person's front window.
	Read(ctx context.Context) (screen.Glance, error)
	// Acting is Brain on the person's screen now, nil when it isn't.
	Acting() *QuickScreenActing
	// Stop ends Brain's use of the screen: the person's Stop, which holds until Asked.
	Stop()
	// Asked hears that the person sent worker a message, text (Brain's Host: it may use the screen again, and
	// text is the run's task).
	Asked(worker, text string)
}

// QuickScreenActing is Brain using the person's screen: since when, the person's ask it works on (one line), how
// many steps it took, and what it acts on now, in points on the screen (the app outlines it).
type QuickScreenActing struct {
	Since  time.Time        `json:"since"`
	Task   string           `json:"task,omitempty"`
	Steps  int              `json:"steps"`
	Target *QuickScreenRect `json:"target,omitempty"`
}

// QuickScreenRect is a frame in points from the primary display's top left.
type QuickScreenRect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// QuickScreenChanged tells the connected apps Screen in Quick Chat's state when it changed since last told: the
// run card, the outline and the menu bar cat follow it at once.
func (s *Server) QuickScreenChanged() {
	if s.quickScreen == nil {
		return
	}
	state := quickScreenState{Type: "quick_screen", Enabled: s.quickScreen.Enabled(), Acting: s.quickScreen.Acting()}
	data, err := json.Marshal(state)
	if err != nil {
		return
	}
	s.glanceMu.Lock()
	same := bytes.Equal(data, s.quickScreenTold)
	s.quickScreenTold = data
	s.glanceMu.Unlock()
	if !same {
		s.broadcast(data)
	}
}

// SetQuickScreen installs Screen in Quick Chat; without it /quick-screen answers 404, and the app shows no switch.
// Readings left unsent when Mewla last stopped (it quit with Quick Chat open) are deleted now.
func (s *Server) SetQuickScreen(q QuickScreen) {
	s.quickScreen = q
	s.dropUnsentGlances()
}

type quickScreenState struct {
	Type    string             `json:"type,omitempty"`
	Enabled bool               `json:"enabled"`
	Acting  *QuickScreenActing `json:"acting,omitempty"`
}

// quickScreenRead is a glance as the app attaches it: what the chip names, and the files for the message.
type quickScreenRead struct {
	App         string            `json:"app"`
	BundleID    string            `json:"bundle_id,omitempty"`
	Window      string            `json:"window,omitempty"`
	URL         string            `json:"url,omitempty"`
	Attachments []attachment.File `json:"attachments"`
	// Nothing is set when there was nothing to read (only Mewla's own windows in front).
	Nothing bool `json:"nothing,omitempty"`
}

// localOnly says the request comes from this computer's own app (clientaddr.Local: over loopback, to a loopback host,
// not through Mewla Relay, a proxy or a tunnel). A paired phone never reads what is on this computer's screen.
func localOnly(r *http.Request) bool { return clientaddr.Local(r) }

// handleQuickScreen: GET the switch and whether Brain is on the screen; POST {"enabled": bool} sets the switch,
// {"stop": true} is the person's Stop. A change binds its signature to the body, like /watch.
func (s *Server) handleQuickScreen(w http.ResponseWriter, r *http.Request) {
	if s.quickScreen == nil {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodGet:
		if _, ok := s.authenticateRequest(w, r, "mewla-quick-screen:GET:/quick-screen"); !ok {
			return
		}
	case http.MethodPost:
		body, ok := s.quickScreenBody(w, r, "mewla-quick-screen:POST:/quick-screen")
		if !ok {
			return
		}
		var change struct {
			Enabled *bool             `json:"enabled"`
			Stop    bool              `json:"stop"`
			Drop    []attachment.File `json:"drop"`
		}
		if err := json.Unmarshal(body, &change); err != nil || (change.Enabled == nil && !change.Stop && len(change.Drop) == 0) {
			http.Error(w, "send enabled, stop or drop", http.StatusBadRequest)
			return
		}
		// A glance the person dropped (×, or Quick Chat closed unsent) is not kept: only its own files go.
		for _, file := range change.Drop {
			if s.glanceMade(file.Path, false) {
				if confined, err := s.uploadStore.Confine(file); err == nil {
					_ = s.uploadStore.Remove(confined)
				}
			}
		}
		if change.Stop {
			s.quickScreen.Stop()
		}
		if change.Enabled != nil {
			if _, err := s.quickScreen.SetEnabled(*change.Enabled); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.Method == http.MethodPost {
		s.QuickScreenChanged()
	}
	writeNoStoreJSON(w, quickScreenState{Enabled: s.quickScreen.Enabled(), Acting: s.quickScreen.Acting()})
}

// handleQuickScreenRead reads the person's front window once and keeps it as attachments for the next message: the
// text as Markdown, and a picture of the window alone when its text says little. Only this computer's own app asks,
// only while the switch is on.
func (s *Server) handleQuickScreenRead(w http.ResponseWriter, r *http.Request) {
	if s.quickScreen == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if _, ok := s.quickScreenBody(w, r, "mewla-quick-screen:POST:/quick-screen/read"); !ok {
		return
	}
	if !localOnly(r) {
		http.Error(w, "only this computer's own app reads its screen", http.StatusForbidden)
		return
	}
	if !s.quickScreen.Enabled() {
		http.Error(w, "Screen in Quick Chat is off (Settings → Labs)", http.StatusConflict)
		return
	}
	glance, err := s.quickScreen.Read(r.Context())
	if errors.Is(err, screen.ErrGlanceNothing) {
		writeNoStoreJSON(w, quickScreenRead{Nothing: true, Attachments: []attachment.File{}})
		return
	}
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, screen.ErrPermissions) {
			status = http.StatusPreconditionFailed
		}
		http.Error(w, err.Error(), status)
		return
	}
	out := quickScreenRead{App: glance.App, BundleID: glance.BundleID, Window: glance.Window, URL: glance.URL}
	limits := productionUploadLimits()
	save := func(name, contentType string, data []byte) error {
		file, err := s.uploadStore.Save(r.Context(), bytes.NewReader(data), attachment.File{Name: name, ContentType: contentType, Size: int64(len(data))},
			attachment.Limits{FileBytes: limits.fileBytes, StoreBytes: limits.storeBytes, Retention: limits.retention})
		if err == nil {
			out.Attachments = append(out.Attachments, file)
			s.glanceMade(file.Path, true)
		}
		return err
	}
	name := glancePrefix + glanceFileName(glance.App)
	if err := save(name+".md", "text/markdown", []byte(glance.Markdown())); err != nil {
		http.Error(w, err.Error(), http.StatusInsufficientStorage)
		return
	}
	if len(glance.Image) > 0 {
		if err := save(name+".png", "image/png", glance.Image); err != nil {
			http.Error(w, err.Error(), http.StatusInsufficientStorage)
			return
		}
	}
	writeNoStoreJSON(w, out)
}

// quickScreenBody reads a small body and checks the signature over it.
func (s *Server) quickScreenBody(w http.ResponseWriter, r *http.Request, purpose string) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if err != nil {
		http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
		return nil, false
	}
	sum := sha256.Sum256(body)
	if _, ok := s.authenticateRequest(w, r, purpose+":sha256="+hex.EncodeToString(sum[:])); !ok {
		return nil, false
	}
	return body, true
}

// glanceMade records a file a glance made (add), or says whether path is one and forgets it: a drop removes only
// those, never another upload. The files not yet sent or dropped are kept on disk too, so a reading left when
// Mewla stops is deleted when it starts.
func (s *Server) glanceMade(path string, add bool) bool {
	s.glanceMu.Lock()
	defer s.glanceMu.Unlock()
	if add {
		if s.glanceFiles == nil {
			s.glanceFiles = map[string]bool{}
		}
		s.glanceFiles[path] = true
		s.saveUnsentGlancesLocked()
		return true
	}
	made := s.glanceFiles[path]
	if made {
		delete(s.glanceFiles, path)
		s.saveUnsentGlancesLocked()
	}
	return made
}

// personAsked tells Screen in Quick Chat that the person sent worker a message, text.
func (s *Server) personAsked(worker, text string) {
	if s.quickScreen != nil {
		s.quickScreen.Asked(strings.TrimSpace(worker), text)
	}
}

// glancesSent forgets the glance files a message carried: they are the person's message now, kept like any upload.
func (s *Server) glancesSent(files []attachment.File) {
	for _, file := range files {
		s.glanceMade(file.Path, false)
	}
}

// unsentGlancesPath lists the glance files neither sent nor dropped, beside the upload directory.
func (s *Server) unsentGlancesPath() string {
	if s.uploadDir == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(s.uploadDir), "quick-screen-unsent.json")
}

func (s *Server) saveUnsentGlancesLocked() {
	path := s.unsentGlancesPath()
	if path == "" {
		return
	}
	if len(s.glanceFiles) == 0 {
		_ = os.Remove(path)
		return
	}
	paths := make([]string, 0, len(s.glanceFiles))
	for file := range s.glanceFiles {
		paths = append(paths, file)
	}
	sort.Strings(paths)
	data, _ := json.Marshal(paths)
	_ = atomicfile.Write(path, data, 0600)
}

// dropUnsentGlances deletes the readings a previous run left unsent; only upload-store files are removed.
func (s *Server) dropUnsentGlances() {
	path := s.unsentGlancesPath()
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var paths []string
	_ = json.Unmarshal(data, &paths)
	for _, file := range paths {
		if confined, err := s.uploadStore.Confine(attachment.File{Path: file}); err == nil {
			_ = s.uploadStore.Remove(confined)
		}
	}
	_ = os.Remove(path)
}

// glancePrefix starts the name of every file a glance makes.
const glancePrefix = "Screen — "

// glanceFileName is an app's name fit for a file name.
func glanceFileName(app string) string {
	name := strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == ':' || r < ' ' {
			return '-'
		}
		return r
	}, strings.TrimSpace(app))
	if name == "" {
		return "window"
	}
	return name
}

func writeNoStoreJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}
