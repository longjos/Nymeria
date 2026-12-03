package tailgate

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
)

// IdentityStore is the part of store.Store that keeps the app identity.
type IdentityStore interface {
	LoadTailgateIdentity() ([]byte, error)
	SaveTailgateIdentity(seed []byte) error
}

// LoadOrCreateIdentity returns this install's app identity (apps.md §1:
// one ed25519 key per install, forever). The first call makes and stores
// it; the store keeps the first writer's seed, and that stored seed is what
// is returned, so two racing callers agree. It survives unlinking.
func LoadOrCreateIdentity(st IdentityStore) (ed25519.PrivateKey, error) {
	seed, err := st.LoadTailgateIdentity()
	if err != nil {
		return nil, err
	}
	if seed == nil {
		fresh := make([]byte, ed25519.SeedSize)
		if _, err := rand.Read(fresh); err != nil {
			return nil, fmt.Errorf("tailgate identity: %w", err)
		}
		err := st.SaveTailgateIdentity(fresh)
		wipe(fresh)
		if err != nil {
			return nil, err
		}
		if seed, err = st.LoadTailgateIdentity(); err != nil {
			return nil, err
		}
	}
	if len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("tailgate identity: stored seed is %d bytes, want %d", len(seed), ed25519.SeedSize)
	}
	return ed25519.NewKeyFromSeed(seed), nil
}
