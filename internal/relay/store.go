package relay

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

type device struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	OS    string `json:"os"`
	Owner int64  `json:"owner"`
	Phone string `json:"phoneHash"`
	Hash  string `json:"hash"`
}

// The relay only persists membership and a hash of a random reconnect token.
// One process owns a registry. Only pair and revoke operations touch the disk.
type registry struct {
	path    string
	devices map[string]device
}

func loadRegistry(path string) (registry, error) {
	s := registry{path: path, devices: map[string]device{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err = json.Unmarshal(data, &s.devices); err != nil || s.devices == nil {
		return s, errors.New("设备记录损坏，请检查备份")
	}
	for id, d := range s.devices {
		if id != d.ID || len(id) != 32 || !secretPattern.MatchString(d.Phone) || !secretPattern.MatchString(d.Hash) || d.Owner < 1 || !validName(d.Name) || d.OS != "linux" && d.OS != "windows" {
			return s, errors.New("设备记录不属于随行独立版，请指定独立的存储位置")
		}
	}
	return s, nil
}

func (d device) belongsTo(p phone) bool {
	return d.Owner == p.label && d.Phone != "" && subtle.ConstantTimeCompare([]byte(d.Phone), []byte(p.hash)) == 1
}

func tokenHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func (d device) matches(secret string) bool {
	return len(secret) == 64 && subtle.ConstantTimeCompare([]byte(tokenHash(secret)), []byte(d.Hash)) == 1
}

func (s *registry) save() error {
	b, err := json.Marshal(s.devices)
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".pair-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), s.path)
}

func (s *registry) bind(d device) error {
	s.devices[d.ID] = d
	if err := s.save(); err != nil {
		delete(s.devices, d.ID)
		return err
	}
	return nil
}

func (s *registry) revoke(d device) error {
	delete(s.devices, d.ID)
	if err := s.save(); err != nil {
		s.devices[d.ID] = d
		return err
	}
	return nil
}
