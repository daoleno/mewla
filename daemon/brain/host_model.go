package brain

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/work"
)

// HostModelChoice is the model and effort the person picked for Brain's own
// host Session on one executor, in its agent's words ("opus", "high"). The
// agent keeps a pick only for the session it made it in ("for this session
// only"), so Brain starts its next host on it: a host started again (its
// Session gone, a new chat, the executor switched back) runs what the person
// chose, not the executor's defaults (11-29).
type HostModelChoice struct {
	Model     string    `json:"model,omitempty"`
	Effort    string    `json:"effort,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

type hostModelFile struct {
	Executors map[string]HostModelChoice `json:"executors"`
}

func (s *Store) hostModelPath() string {
	return filepath.Join(s.statePath(), "host_model.json")
}

func (s *Store) readHostModelLocked() (hostModelFile, error) {
	raw, err := os.ReadFile(s.hostModelPath())
	if errors.Is(err, os.ErrNotExist) || (err == nil && len(bytes.TrimSpace(raw)) == 0) {
		return hostModelFile{Executors: map[string]HostModelChoice{}}, nil
	}
	if err != nil {
		return hostModelFile{}, err
	}
	var file hostModelFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return hostModelFile{}, err
	}
	if file.Executors == nil {
		file.Executors = map[string]HostModelChoice{}
	}
	return file, nil
}

// HostModelChoice is the pick kept for Brain's host on an executor.
func (s *Store) HostModelChoice(executorID string) (HostModelChoice, bool) {
	if s == nil {
		return HostModelChoice{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	file, err := s.readHostModelLocked()
	if err != nil {
		return HostModelChoice{}, false
	}
	choice, ok := file.Executors[strings.TrimSpace(executorID)]
	return choice, ok && (choice.Model != "" || choice.Effort != "")
}

// SetHostModelChoice keeps the pick for Brain's host on an executor.
func (s *Store) SetHostModelChoice(executorID string, choice HostModelChoice) error {
	executorID = strings.TrimSpace(executorID)
	if s == nil || executorID == "" {
		return errors.New("brain host model choice needs an executor")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	file, err := s.readHostModelLocked()
	if err != nil {
		// An unreadable file is replaced: it holds nothing else.
		file = hostModelFile{Executors: map[string]HostModelChoice{}}
	}
	choice.Model, choice.Effort = strings.TrimSpace(choice.Model), strings.TrimSpace(choice.Effort)
	if choice.UpdatedAt.IsZero() {
		choice.UpdatedAt = time.Now().UTC()
	}
	file.Executors[executorID] = choice
	return writeJSONFile(s.hostModelPath(), file)
}

// RecordHostModelChoice keeps a model switch made in a Session when that
// Session is Brain's host: the model and the effort the agent runs after it.
func (s *Service) RecordHostModelChoice(workerID, model, effort string) error {
	if s == nil || s.store == nil {
		return nil
	}
	host, err := s.store.HostSession()
	if err != nil {
		return err
	}
	if id := strings.TrimSpace(workerID); id == "" || id != strings.TrimSpace(host.ID) || strings.TrimSpace(host.ExecutorID) == "" {
		return nil
	}
	return s.store.SetHostModelChoice(host.ExecutorID, HostModelChoice{Model: model, Effort: effort})
}

// withHostModelChoice starts a Claude host on the pick kept for its executor.
func (s *Service) withHostModelChoice(executor work.WorkerExecutor, command string) string {
	if s == nil || s.store == nil {
		return command
	}
	choice, ok := s.store.HostModelChoice(executor.ID)
	if !ok {
		return command
	}
	return work.WithClaudeModelEffort(command, choice.Model, choice.Effort)
}

// HostModelAndEffort returns the person's last pick for this executor.
// Callers resolve the executor once, so a concurrent switch cannot mix agents.
func (s *Service) HostModelAndEffort(executorID string) (model, effort string) {
	if s == nil || s.store == nil {
		return "", ""
	}
	pick, _ := s.store.HostModelChoice(executorID)
	return pick.Model, pick.Effort
}
