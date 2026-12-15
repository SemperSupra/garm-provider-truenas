package truenasstore

import (
	"errors"
	"testing"

	"github.com/SemperSupra/garm-provider-truenas/internal/provider"
)

func TestPublicRealizedComposeRoot(t *testing.T) {
	t.Run("named-volume", func(t *testing.T) {
		doc := fixedComposeDoc(t)
		doc["volumes"] = map[string]any{"fixture": map[string]any{}}
		_, err := decodeApp(*appFromCompose(fixedSpec().Name, "STOPPED", encodeComposeDoc(t, doc)))
		if !errors.Is(err, provider.ErrManagedDrift) {
			t.Fatalf("extra root volume accepted: %v", err)
		}
	})
	t.Run("project-name", func(t *testing.T) {
		doc := fixedComposeDoc(t)
		doc["name"] = "fixture"
		_, err := decodeApp(*appFromCompose(fixedSpec().Name, "STOPPED", encodeComposeDoc(t, doc)))
		if !errors.Is(err, provider.ErrManagedDrift) {
			t.Fatalf("extra root project name accepted: %v", err)
		}
	})
}
