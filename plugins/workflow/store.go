package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/liangyt123/stepharbor/src/dag"
)

const MaxDefinitionBytes = 1 << 20

var (
	ErrDefinitionNotFound = errors.New("workflow: definition version not found")
	ErrDefinitionExists   = errors.New("workflow: definition version already exists")
)

type DefinitionRef struct {
	ID          string `json:"id"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
	Digest      string `json:"digest"`
}

// Store is append-only: an ID/version pair is immutable. Publish improvements
// as a new version so running graphs retain their original definition.
type Store interface {
	Save(context.Context, Definition) error
	Get(context.Context, string, string) (Definition, error)
	List(context.Context, string) ([]DefinitionRef, error)
	Close() error
}

type FileStore struct {
	root string
	mu   sync.Mutex
}

func OpenFileStore(directory string) (*FileStore, error) {
	if directory == "" {
		return nil, errors.New("workflow: definition directory required")
	}
	root, err := filepath.Abs(directory)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("workflow: definition path must be a real directory")
	}
	return &FileStore{root: root}, nil
}

func (s *FileStore) Close() error { return nil }

func (s *FileStore) Save(ctx context.Context, definition Definition) error {
	if s == nil || ctx == nil {
		return errors.New("workflow: store and context required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := Compile(definition, dag.Limits{MaxNodes: 1000, MaxParallel: 1000}); err != nil {
		return err
	}
	raw, err := json.Marshal(definition)
	if err != nil || len(raw) > MaxDefinitionBytes {
		return errors.New("workflow: invalid or oversized definition")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	directory := filepath.Join(s.root, definition.ID)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return err
	}
	directoryInfo, err := os.Lstat(directory)
	if err != nil || !directoryInfo.IsDir() || directoryInfo.Mode()&os.ModeSymlink != 0 {
		return errors.New("workflow: definition directory must be a real directory")
	}
	temporary, err := os.CreateTemp(directory, ".workflow-*.tmp")
	if err != nil {
		return err
	}
	temporaryName := temporary.Name()
	defer os.Remove(temporaryName)
	if err := temporary.Chmod(0600); err != nil {
		temporary.Close()
		return err
	}
	if _, err := temporary.Write(raw); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	target := filepath.Join(directory, definition.Version+".json")
	if err := os.Link(temporaryName, target); err != nil {
		if os.IsExist(err) {
			return ErrDefinitionExists
		}
		return err
	}
	return nil
}

func (s *FileStore) Get(ctx context.Context, id, version string) (Definition, error) {
	if s == nil || ctx == nil || !idPattern.MatchString(id) || !versionPattern.MatchString(version) {
		return Definition{}, errors.New("workflow: invalid definition key")
	}
	if err := ctx.Err(); err != nil {
		return Definition{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	directory := filepath.Join(s.root, id)
	directoryInfo, err := os.Lstat(directory)
	if os.IsNotExist(err) {
		return Definition{}, ErrDefinitionNotFound
	}
	if err != nil || !directoryInfo.IsDir() || directoryInfo.Mode()&os.ModeSymlink != 0 {
		return Definition{}, errors.New("workflow: invalid definition directory")
	}
	path := filepath.Join(directory, version+".json")
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return Definition{}, ErrDefinitionNotFound
	}
	if err != nil {
		return Definition{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > MaxDefinitionBytes {
		return Definition{}, errors.New("workflow: invalid stored definition file")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Definition{}, err
	}
	definition, err := DecodeDefinition(raw)
	if err != nil || definition.ID != id || definition.Version != version {
		return Definition{}, errors.New("workflow: stored definition is invalid")
	}
	return definition, nil
}

func (s *FileStore) List(ctx context.Context, id string) ([]DefinitionRef, error) {
	if s == nil || ctx == nil || (id != "" && !idPattern.MatchString(id)) {
		return nil, errors.New("workflow: invalid definition lookup")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	directories := []string{id}
	if id == "" {
		entries, err := os.ReadDir(s.root)
		if err != nil {
			return nil, err
		}
		directories = directories[:0]
		for _, entry := range entries {
			if entry.IsDir() && idPattern.MatchString(entry.Name()) {
				directories = append(directories, entry.Name())
			}
		}
	}
	var out []DefinitionRef
	for _, workflowID := range directories {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		directory := filepath.Join(s.root, workflowID)
		info, err := os.Lstat(directory)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("workflow: invalid definition directory")
		}
		entries, err := os.ReadDir(directory)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			version := strings.TrimSuffix(entry.Name(), ".json")
			if !versionPattern.MatchString(version) {
				continue
			}
			definition, err := readDefinition(filepath.Join(directory, entry.Name()))
			if err != nil {
				return nil, err
			}
			if definition.ID != workflowID || definition.Version != version {
				return nil, errors.New("workflow: stored definition key mismatch")
			}
			compiled, err := Compile(definition, dag.Limits{MaxNodes: 1000, MaxParallel: 1000})
			if err != nil {
				return nil, err
			}
			out = append(out, DefinitionRef{ID: workflowID, Version: version, Description: definition.Description, Digest: compiled.Digest})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ID == out[j].ID {
			return out[i].Version < out[j].Version
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func readDefinition(path string) (Definition, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return Definition{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > MaxDefinitionBytes {
		return Definition{}, fmt.Errorf("workflow: invalid stored definition file")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Definition{}, err
	}
	return DecodeDefinition(raw)
}

var _ Store = (*FileStore)(nil)
