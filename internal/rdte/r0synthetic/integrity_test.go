package r0synthetic

import "testing"

func assignIDs(e *Expected, w *Window, local, forge string) {
	e.ControllerID, e.ForgeID = local, forge
	w.ControllerBefore.ResourceID, w.ControllerAfter.ResourceID = local, local
	w.ControllerBefore.ControllerForgeID, w.ControllerAfter.ControllerForgeID = forge, forge
	w.ForgeBefore.ResourceID, w.ForgeAfter.ResourceID = forge, forge
}

func TestCanonicalNumericIdentity(t *testing.T) {
	for _, c := range []struct {
		name, local, forge string
		want               Verdict
	}{
		{"zero local", "0", "700", Unknown},
		{"zero forge", "10", "0", Unknown},
		{"negative local", "-1", "700", Unknown},
		{"negative forge", "10", "-1", Unknown},
		{"leading zero", "010", "700", Unknown},
		{"sign prefix", "10", "+700", Unknown},
		{"text instead of number", "native", "700", Unknown},
		{"local overflow", "18446744073709551616", "700", Unknown},
		{"forge overflow", "10", "9223372036854775808", Unknown},
		{"exact large values", "18446744073709551615", "9223372036854775807", AgreementOnly},
		{"equal numbers distinct namespaces", "700", "700", AgreementOnly},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, w := baseline()
			assignIDs(&e, &w, c.local, c.forge)
			if got := Assess(e, w); got != c.want {
				t.Fatalf("got %s want %s", got, c.want)
			}
		})
	}
}

func TestUnambiguousLabelTuples(t *testing.T) {
	for _, c := range []struct {
		name          string
		before, after []Label
		want          Verdict
	}{
		{"separator within a name", []Label{{"a|Custom:b", "Custom"}}, []Label{{"a", "Custom"}, {"b", "Custom"}}, ObservationChanged},
		{"separator within a kind", []Label{{"b:c", "Custom"}}, []Label{{"c", "Custom:b"}}, ObservationChanged},
		{"distinct tuples not duplicate keys", []Label{{"b:c", "Custom"}, {"c", "Custom:b"}}, []Label{{"c", "Custom:b"}, {"b:c", "Custom"}}, AgreementOnly},
		{"actual repeated tuple", []Label{{"a", "Custom"}, {"a", "Custom"}}, []Label{{"a", "Custom"}, {"a", "Custom"}}, Unknown},
		{"reorder delimiter-bearing labels", []Label{{"a|b", "Custom"}, {"x:y", "Custom"}}, []Label{{"x:y", "Custom"}, {"a|b", "Custom"}}, AgreementOnly},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, w := baseline()
			base := Label{e.ScaleSetName, "System"}
			w.ForgeBefore.Labels = append([]Label{base}, c.before...)
			w.ForgeAfter.Labels = append([]Label{base}, c.after...)
			if got := Assess(e, w); got != c.want {
				t.Fatalf("got %s want %s", got, c.want)
			}
		})
	}
}
