package shell

import (
	"errors"

	"github.com/egoist/mygo"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

// secretStore adapts MyGo's credential store to port.SecretStore, mapping
// its "not found" to port.ErrSecretNotFound.
type secretStore struct {
	get func(key string) ([]byte, error)
	set func(key string, value []byte) error
	del func(key string) error
}

func (s secretStore) Get(key string) ([]byte, error) {
	v, err := s.get(key)
	if errors.Is(err, mygo.ErrSecretNotFound) {
		return nil, port.ErrSecretNotFound
	}
	return v, err
}

func (s secretStore) Set(key string, value []byte) error { return s.set(key, value) }

func (s secretStore) Delete(key string) error {
	err := s.del(key)
	if errors.Is(err, mygo.ErrSecretNotFound) {
		return nil
	}
	return err
}

// secretService is the store's service: the identifier, or the test
// builds' AINM_SECRET_SERVICE.
func secretService() string {
	if s := overrides.secretService(); s != "" {
		return s
	}
	return Identifier
}

// openSecrets returns the system credential store, or nil when there is
// none (no Secret Service, no session bus): the core then remembers no
// session and the interface says why (port.Options.Secrets).
func openSecrets() port.SecretStore {
	m := mygo.Secrets.Service(secretService())
	s := secretStore{get: m.Get, set: m.Set, del: m.Delete}
	if !storeAvailable(s) {
		return nil
	}
	return s
}

// storeAvailable reads a key that is never written: a store answers "not
// found"; errors.ErrUnsupported means there is none.
func storeAvailable(s port.SecretStore) bool {
	_, err := s.Get("ainm-availability-probe")
	return err == nil || errors.Is(err, port.ErrSecretNotFound)
}
