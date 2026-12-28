// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package credentials

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

// ErrNoSavedLogin: the agent has no saved login of that name in the workspace.
var ErrNoSavedLogin = errors.New("credentials: no saved login of this name")

// SavedLogin describes the kept signed-in state of a website. The state
// itself, cookies and local storage, is a separate part of the same file.
type SavedLogin struct {
	Name    string    `json:"name"`
	Sites   []string  `json:"sites"`
	SavedAt time.Time `json:"saved_at"`
}

// SavedLogins keeps the saved logins next to the encrypted store: one file per
// login in the program's own folder, which no agent can open. Every login
// belongs to one agent in one workspace.
//
// The files have a key of their own that lies encrypted in the store. So the
// files stay readable when the store's passphrase changes.
type SavedLogins struct{ store *Store }

// NewSavedLogins returns the saved logins that belong to store.
func NewSavedLogins(store *Store) *SavedLogins { return &SavedLogins{store: store} }

// savedLoginFile is the file of one saved login. The description is sealed
// apart from the contents, so a list doesn't open the contents.
type savedLoginFile struct {
	Version  int      `json:"version"`
	About    encEntry `json:"about"`
	Contents encEntry `json:"contents"`
}

const (
	savedLoginFileVersion = 1
	savedLoginSuffix      = ".json"
	// savedLoginKeyName binds the sealed key to its purpose.
	savedLoginKeyName = "saved_login_key"
)

func (l *SavedLogins) root() string {
	return filepath.Join(filepath.Dir(l.store.Path()), "system", "browser_logins")
}

// savedLoginPart turns an id or a name into a file name.
func savedLoginPart(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])
}

func (l *SavedLogins) folder(workspaceID, agentID string) string {
	return filepath.Join(l.root(), savedLoginPart(workspaceID), savedLoginPart(agentID))
}

// sealName is what a part of a file is sealed under: a file that is moved to
// another agent, workspace or name can't be opened there.
func (l *SavedLogins) sealName(path, part string) string {
	rel, err := filepath.Rel(l.root(), path)
	if err != nil {
		rel = path
	}
	return "saved_login/" + filepath.ToSlash(rel) + "/" + part
}

// Save keeps a login. One of the same name is replaced.
func (l *SavedLogins) Save(workspaceID, agentID string, login SavedLogin, contents []byte) (replaced bool, err error) {
	if workspaceID == "" || agentID == "" || login.Name == "" {
		return false, errors.New("credentials: a saved login needs a workspace, an agent and a name")
	}
	key, err := l.store.savedLoginKey(true)
	if err != nil {
		return false, err
	}
	defer wipe(key)
	about, err := json.Marshal(login)
	if err != nil {
		return false, fmt.Errorf("credentials: saved login: %w", err)
	}
	path := l.path(workspaceID, agentID, login.Name)
	file := savedLoginFile{Version: savedLoginFileVersion}
	if file.About, err = encrypt(key, l.sealName(path, "about"), about); err != nil {
		return false, err
	}
	if file.Contents, err = encrypt(key, l.sealName(path, "contents"), contents); err != nil {
		return false, err
	}
	data, err := json.Marshal(file)
	if err != nil {
		return false, fmt.Errorf("credentials: saved login: %w", err)
	}
	if mkdirErr := os.MkdirAll(filepath.Dir(path), 0o700); mkdirErr != nil {
		return false, fmt.Errorf("credentials: saved login: %w", mkdirErr)
	}
	_, err = os.Lstat(path)
	replaced = err == nil
	if err := fileutil.WriteFileAtomic(path, data, 0o600); err != nil {
		return false, fmt.Errorf("credentials: saved login: %w", err)
	}
	return replaced, nil
}

// List describes the logins the agent saved in the workspace, sorted by name.
// Logins that can't be read are left out and named by the error; the others
// are returned with it.
func (l *SavedLogins) List(workspaceID, agentID string) ([]SavedLogin, error) {
	folder := l.folder(workspaceID, agentID)
	entries, err := os.ReadDir(folder)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("credentials: saved logins: %w", err)
	}
	key, err := l.store.savedLoginKey(false)
	if err != nil {
		return nil, err
	}
	defer wipe(key)
	var logins []SavedLogin
	var failed []error
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), savedLoginSuffix) {
			continue
		}
		login, _, err := l.open(key, filepath.Join(folder, entry.Name()), false)
		switch {
		case errors.Is(err, ErrNoSavedLogin): // deleted while listing
		case err != nil:
			failed = append(failed, err)
		default:
			logins = append(logins, login)
		}
	}
	sort.Slice(logins, func(i, j int) bool { return logins[i].Name < logins[j].Name })
	return logins, errors.Join(failed...)
}

// Read returns a saved login with its contents, or ErrNoSavedLogin.
func (l *SavedLogins) Read(workspaceID, agentID, name string) (SavedLogin, []byte, error) {
	path := l.path(workspaceID, agentID, name)
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return SavedLogin{}, nil, ErrNoSavedLogin
	}
	key, err := l.store.savedLoginKey(false)
	if err != nil {
		return SavedLogin{}, nil, err
	}
	defer wipe(key)
	return l.open(key, path, true)
}

func (l *SavedLogins) path(workspaceID, agentID, name string) string {
	return filepath.Join(l.folder(workspaceID, agentID), savedLoginPart(name)+savedLoginSuffix)
}

func (l *SavedLogins) open(key []byte, path string, withContents bool) (SavedLogin, []byte, error) {
	// #nosec G304 -- path is a file in the store's own folder: path builds it from
	// hashes only, and List takes it from that folder.
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return SavedLogin{}, nil, ErrNoSavedLogin
	}
	if err != nil {
		return SavedLogin{}, nil, fmt.Errorf("credentials: saved login: %w", err)
	}
	var file savedLoginFile
	if jsonErr := json.Unmarshal(data, &file); jsonErr != nil {
		return SavedLogin{}, nil, fmt.Errorf("credentials: saved login: %w", jsonErr)
	}
	if file.Version != savedLoginFileVersion {
		return SavedLogin{}, nil, fmt.Errorf("credentials: saved login: unknown file version %d", file.Version)
	}
	about, err := decrypt(key, l.sealName(path, "about"), file.About)
	if err != nil {
		return SavedLogin{}, nil, err
	}
	var login SavedLogin
	if jsonErr := json.Unmarshal([]byte(about), &login); jsonErr != nil {
		return SavedLogin{}, nil, fmt.Errorf("credentials: saved login: %w", jsonErr)
	}
	if !withContents {
		return login, nil, nil
	}
	contents, err := decrypt(key, l.sealName(path, "contents"), file.Contents)
	if err != nil {
		return SavedLogin{}, nil, err
	}
	return login, []byte(contents), nil
}

// Remove deletes one saved login, or returns ErrNoSavedLogin. It needs no key,
// so a login that can't be read can still be deleted.
func (l *SavedLogins) Remove(workspaceID, agentID, name string) error {
	err := os.Remove(l.path(workspaceID, agentID, name))
	if errors.Is(err, os.ErrNotExist) {
		return ErrNoSavedLogin
	}
	if err != nil {
		return fmt.Errorf("credentials: saved login: %w", err)
	}
	return nil
}

// RemoveAll deletes the saved logins of an agent, of a workspace, or of both.
// An empty argument stands for "any"; both empty deletes nothing.
func (l *SavedLogins) RemoveAll(workspaceID, agentID string) error {
	if workspaceID == "" && agentID == "" {
		return nil
	}
	workspaces := []string{savedLoginPart(workspaceID)}
	if workspaceID == "" {
		entries, err := os.ReadDir(l.root())
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("credentials: saved logins: %w", err)
		}
		workspaces = nil
		for _, entry := range entries {
			workspaces = append(workspaces, entry.Name())
		}
	}
	var failed []error
	for _, workspace := range workspaces {
		folder := filepath.Join(l.root(), workspace)
		if agentID != "" {
			folder = filepath.Join(folder, savedLoginPart(agentID))
		}
		if err := os.RemoveAll(folder); err != nil {
			failed = append(failed, fmt.Errorf("credentials: saved logins: %w", err))
		}
	}
	return errors.Join(failed...)
}

// savedLoginKey returns the key of the saved logins. create makes one when the
// store has none yet.
func (s *Store) savedLoginKey(create bool) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key == nil {
		return nil, ErrStoreLocked
	}
	sf, err := s.loadFileInternal()
	if err != nil {
		return nil, err
	}
	if sf.SavedLoginKey == nil && create {
		fresh := make([]byte, keyLen)
		if _, randErr := io.ReadFull(rand.Reader, fresh); randErr != nil {
			return nil, fmt.Errorf("credentials: key of the saved logins: %w", randErr)
		}
		defer wipe(fresh)
		sealed, sealErr := encrypt(s.key, savedLoginKeyName, []byte(hex.EncodeToString(fresh)))
		if sealErr != nil {
			return nil, sealErr
		}
		err = s.transact(func(current *storeFile) error {
			// Another process may have made one in the meantime.
			if current.SavedLoginKey == nil {
				current.SavedLoginKey = &sealed
				if saveErr := s.saveFileNoLock(current); saveErr != nil {
					return saveErr
				}
			}
			sf = current
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	if sf.SavedLoginKey == nil {
		return nil, errors.New("credentials: the key of the saved logins is missing")
	}
	text, err := decrypt(s.key, savedLoginKeyName, *sf.SavedLoginKey)
	if err != nil {
		return nil, err
	}
	key, err := hex.DecodeString(text)
	if err != nil || len(key) != keyLen {
		return nil, &EntryEncodingError{Name: savedLoginKeyName, Err: errors.New("not a key")}
	}
	return key, nil
}
