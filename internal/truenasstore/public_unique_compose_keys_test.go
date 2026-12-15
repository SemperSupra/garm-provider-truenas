package truenasstore

import "testing"

func TestPublicComposeListRequiresUniqueKeys(t *testing.T) {
	for _, parser := range []struct {
		name string
		read func(any) (map[string]string, error)
	}{
		{"labels", labelMap},
		{"environment", stringMap},
	} {
		t.Run(parser.name, func(t *testing.T) {
			for _, in := range []any{
				map[string]any{"example": "one"},
				map[string]string{"example": "one"},
				[]any{"example=one"},
			} {
				got, err := parser.read(in)
				if err != nil || len(got) != 1 || got["example"] != "one" {
					t.Fatalf("unambiguous input not preserved: %v", err)
				}
			}
			for _, in := range [][]any{
				{"example=one", "example=two"},
				{"example=one", "example=one"},
				{"example=two", "example=one"},
			} {
				got, err := parser.read(in)
				if err == nil || got != nil {
					t.Errorf("repeated key accepted: count=%d, err=%v", len(got), err)
				}
			}
		})
	}
}
