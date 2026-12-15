package truenasstore

import (
	"errors"
	"strings"
	"testing"

	"github.com/SemperSupra/garm-provider-truenas/internal/provider"
)

func TestPublicComposeJSONKeyUniqueness(t *testing.T) {
	compose, err := composeConfig(fixedSpec())
	if err != nil {
		t.Fatal(err)
	}
	body := strings.TrimSuffix(strings.TrimPrefix(compose, "{"), "}")
	target := "\"GARM_RUNNER_FILENAME\":"
	for _, tc := range []struct {
		name, text string
	}{
		{"repeated-root", "{" + body + "," + body + "}"},
		{"repeated-nested", strings.Replace(compose, target, target+"\"fixture\","+target, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.text == compose {
				t.Fatal("fixture did not mutate")
			}
			_, err := decodeApp(*appFromCompose(fixedSpec().Name, "STOPPED", tc.text))
			if !errors.Is(err, provider.ErrManagedDrift) {
				t.Fatalf("expected rejection, got %v", err)
			}
		})
	}
}
