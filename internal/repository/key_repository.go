// Package repository holds files, sockets and calls to other programs.
package repository

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

type Keys struct {
	Client  string            `json:"client"`
	Admin   string            `json:"admin"`
	Workers map[string]string `json:"workers"`
	// Viewer may only read the overview.
	Viewer string `json:"viewer"`
	// Clients are the named keys added beside the built-in two.
	Clients []ClientKey `json:"clients,omitempty"`
	// Password is the dashboard password, hashed. Empty: none set yet.
	Password string `json:"password,omitempty"`
	// Off names the keys that are turned off.
	Off []string `json:"off,omitempty"`
}

type ClientKey struct {
	Name   string `json:"name"`
	Key    string `json:"key"`
	Access string `json:"access,omitempty"` // empty means inference
}

type KeyRepository interface {
	Load() (Keys, error)
	Update(func(*Keys) error) error
}

type KeyRepositoryImpl struct {
	path string
	mu   sync.Mutex
}

func NewKeyRepository(path string) *KeyRepositoryImpl { return &KeyRepositoryImpl{path: path} }

// Load reads the file each time, so a revoked key stops working at once.
func (r *KeyRepositoryImpl) Load() (Keys, error) {
	k := Keys{Workers: map[string]string{}}
	b, err := os.ReadFile(r.path)
	if errors.Is(err, fs.ErrNotExist) {
		return k, nil
	}
	if err != nil {
		return k, err
	}
	err = json.Unmarshal(b, &k)
	if k.Workers == nil {
		k.Workers = map[string]string{}
	}
	return k, err
}

func (r *KeyRepositoryImpl) Update(change func(*Keys) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	k, err := r.Load()
	if err != nil {
		return err
	}
	if err := change(&k); err != nil {
		return err
	}
	b, err := json.MarshalIndent(k, "", "  ")
	if err != nil {
		return err
	}
	return WriteSecret(r.path, b)
}

// WriteSecret replaces path atomically with a file only its owner can read.
func WriteSecret(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*") // created 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, werr := f.Write(b)
	if err := errors.Join(werr, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// NewKey returns 256 random bits.
func NewKey() string {
	b := make([]byte, 32)
	rand.Read(b) // never fails
	return "hive_" + hex.EncodeToString(b)
}
