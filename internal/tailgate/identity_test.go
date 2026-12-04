package tailgate

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"path/filepath"
	"testing"

	"github.com/narvel/nymeria/internal/store"
)

func TestLoadOrCreateIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "id.db")
	st := store.NewSQLiteStore(path)
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	k1, err := LoadOrCreateIdentity(st)
	if err != nil {
		t.Fatal(err)
	}
	if len(k1) != ed25519.PrivateKeySize {
		t.Fatalf("key size %d", len(k1))
	}
	k2, err := LoadOrCreateIdentity(st)
	if err != nil || !bytes.Equal(k1, k2) {
		t.Fatalf("second call made a new key (%v)", err)
	}
	st.Close()

	st2 := store.NewSQLiteStore(path)
	if err := st2.Init(); err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	k3, err := LoadOrCreateIdentity(st2)
	if err != nil || !bytes.Equal(k1, k3) {
		t.Fatalf("identity changed across reopen (%v)", err)
	}
	// The identity outlives a link.
	if err := st2.DeleteTailgateLink(); err != nil {
		t.Fatal(err)
	}
	if k4, _ := LoadOrCreateIdentity(st2); !bytes.Equal(k1, k4) {
		t.Error("identity changed after unlink")
	}
}

type racingIdentityStore struct {
	stored []byte
	saves  int
}

func (r *racingIdentityStore) LoadTailgateIdentity() ([]byte, error) { return r.stored, nil }
func (r *racingIdentityStore) SaveTailgateIdentity(seed []byte) error {
	r.saves++
	// Another writer won the race: first writer wins, ours is ignored.
	if r.stored == nil {
		r.stored = bytes.Repeat([]byte{0x42}, 32)
	}
	return nil
}

func TestLoadOrCreateIdentityFirstWriterWins(t *testing.T) {
	st := &racingIdentityStore{}
	k, err := LoadOrCreateIdentity(st)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(k.Seed(), bytes.Repeat([]byte{0x42}, 32)) {
		t.Error("returned our own seed instead of the stored one")
	}
}

type brokenIdentityStore struct{ seed []byte }

func (b brokenIdentityStore) LoadTailgateIdentity() ([]byte, error) { return b.seed, nil }
func (b brokenIdentityStore) SaveTailgateIdentity([]byte) error     { return errors.New("disk full") }

func TestLoadOrCreateIdentityErrors(t *testing.T) {
	if _, err := LoadOrCreateIdentity(brokenIdentityStore{}); err == nil {
		t.Error("save failure not reported")
	}
	if _, err := LoadOrCreateIdentity(brokenIdentityStore{seed: []byte{1, 2, 3}}); err == nil {
		t.Error("corrupt stored seed accepted")
	}
}
