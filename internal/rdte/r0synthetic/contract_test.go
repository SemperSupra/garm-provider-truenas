package r0synthetic

import (
	"strings"
	"testing"
	"time"
)

func baseline() (Expected, Window) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	e := Expected{Repository: "example/repo", ControllerID: "10", ForgeID: "700", AppID: "runner-controller", ScaleSetName: "sandbox-linux", Provider: "apps", Flavor: "standard", ImmutableImage: "sha256:" + strings.Repeat("a", 64), From: at, Until: at.Add(4 * time.Minute)}
	c := Sample{Source: "controller-get", Repository: e.Repository, ResourceID: e.ControllerID, Name: e.ScaleSetName, ControllerForgeID: e.ForgeID, ObservedAt: at.Add(time.Second), Available: true, Complete: true, Provider: "apps", Flavor: "standard", Capacity: 1, MinIdle: 0, Enabled: true}
	f := Sample{Source: "forge-registration-get", Repository: e.Repository, ResourceID: e.ForgeID, Name: e.ScaleSetName, ObservedAt: at.Add(2 * time.Second), Available: true, Complete: true, Labels: []Label{{Name: e.ScaleSetName, Kind: "System"}}}
	a := Sample{Source: "app-read", Repository: e.Repository, ResourceID: e.AppID, ObservedAt: at.Add(time.Minute), Available: true, Complete: true, ContainerID: "container-example", State: "RUNNING"}
	image := Sample{Source: "image-read", Repository: e.Repository, ResourceID: a.ContainerID, ObservedAt: at.Add(2 * time.Minute), Available: true, Complete: true, ImageDigest: e.ImmutableImage}
	a2 := a
	a2.ObservedAt = at.Add(2*time.Minute + time.Second)
	c2 := c
	c2.ObservedAt = at.Add(3 * time.Minute)
	f2 := f
	f2.ObservedAt = at.Add(3*time.Minute + time.Second)
	return e, Window{ControllerBefore: c, ControllerAfter: c2, ForgeBefore: f, ForgeAfter: f2, AppBefore: a, AppAfter: a2, Image: image}
}

func TestSyntheticR0Matrix(t *testing.T) {
	cases := []struct {
		name  string
		alter func(*Expected, *Window)
		want  Verdict
	}{
		{"agreement is never release approval", func(*Expected, *Window) {}, AgreementOnly},
		{"missing forge", func(_ *Expected, w *Window) { w.ForgeAfter.Available = false }, Unknown},
		{"incomplete controller", func(_ *Expected, w *Window) { w.ControllerBefore.Complete = false }, Unknown},
		{"unknown app source", func(_ *Expected, w *Window) { w.AppAfter.Source = "" }, Unknown},
		{"shared controller and forge source", func(_ *Expected, w *Window) {
			w.ForgeBefore.Source = "controller-get"
			w.ForgeAfter.Source = "controller-get"
		}, Unknown},
		{"wrong numeric forge identity", func(_ *Expected, w *Window) { w.ForgeAfter.ResourceID = "701" }, IdentityConflict},
		{"wrong local controller identity", func(_ *Expected, w *Window) { w.ControllerAfter.ResourceID = "11" }, IdentityConflict},
		{"wrong linked forge id", func(_ *Expected, w *Window) { w.ControllerAfter.ControllerForgeID = "701" }, IdentityConflict},
		{"wrong image container id", func(_ *Expected, w *Window) { w.Image.ResourceID = "foreign" }, IdentityConflict},
		{"app container replaced", func(_ *Expected, w *Window) { w.AppAfter.ContainerID = "new-container" }, ObservationChanged},
		{"app state changed", func(_ *Expected, w *Window) { w.AppAfter.State = "STOPPED" }, ObservationChanged},
		{"controller changed capacity", func(_ *Expected, w *Window) { w.ControllerAfter.Capacity = 2 }, ObservationChanged},
		{"forge labels changed", func(_ *Expected, w *Window) { w.ForgeAfter.Labels = []Label{{Name: "other", Kind: "System"}} }, ObservationChanged},
		{"image read out of order", func(_ *Expected, w *Window) { w.Image.ObservedAt = w.AppAfter.ObservedAt.Add(time.Second) }, ObservationChanged},
		{"host stopped consistently", func(_ *Expected, w *Window) { w.AppBefore.State = "STOPPED"; w.AppAfter.State = "STOPPED" }, ConfigurationDrift},
		{"image digest drift", func(_ *Expected, w *Window) { w.Image.ImageDigest = "sha256:" + strings.Repeat("b", 64) }, ConfigurationDrift},
		{"non-system routing label", func(_ *Expected, w *Window) {
			w.ForgeBefore.Labels = []Label{{Name: "sandbox-linux", Kind: "Custom"}}
			w.ForgeAfter.Labels = []Label{{Name: "sandbox-linux", Kind: "Custom"}}
		}, ConfigurationDrift},
		{"missing routing label", func(_ *Expected, w *Window) { w.ForgeBefore.Labels = []Label{}; w.ForgeAfter.Labels = []Label{} }, ConfigurationDrift},
		{"duplicate native labels", func(_ *Expected, w *Window) {
			v := w.ForgeBefore.Labels[0]
			w.ForgeBefore.Labels = []Label{v, v}
			w.ForgeAfter.Labels = []Label{v, v}
		}, Unknown},
		{"label order is not drift", func(_ *Expected, w *Window) {
			w.ForgeBefore.Labels = append(w.ForgeBefore.Labels, Label{Name: "linux", Kind: "Custom"})
			w.ForgeAfter.Labels = []Label{{Name: "linux", Kind: "Custom"}, {Name: "sandbox-linux", Kind: "System"}}
		}, AgreementOnly},
		{"capacity two is not admitted", func(_ *Expected, w *Window) { w.ControllerBefore.Capacity = 2; w.ControllerAfter.Capacity = 2 }, ConfigurationDrift},
		{"max window exceeded", func(e *Expected, _ *Window) { e.Until = e.From.Add(6 * time.Minute) }, Unknown},
		{"missing expected immutable digest", func(e *Expected, _ *Window) { e.ImmutableImage = "latest" }, Unknown},
		{"malformed digest with matching observed bytes", func(e *Expected, w *Window) {
			e.ImmutableImage = "sha256:" + strings.Repeat("g", 64)
			w.Image.ImageDigest = e.ImmutableImage
		}, Unknown},
		{"missing expected backend", func(e *Expected, _ *Window) { e.Provider = "" }, Unknown},
		{"missing expected profile", func(e *Expected, _ *Window) { e.Flavor = "" }, Unknown},
		{"stable wrong backend", func(_ *Expected, w *Window) { w.ControllerBefore.Provider = "vm"; w.ControllerAfter.Provider = "vm" }, ConfigurationDrift},
		{"stable wrong profile", func(_ *Expected, w *Window) { w.ControllerBefore.Flavor = "gpu"; w.ControllerAfter.Flavor = "gpu" }, ConfigurationDrift},
		{"image source borrowed from controller", func(_ *Expected, w *Window) { w.Image.Source = w.ControllerBefore.Source }, Unknown},
		{"image source borrowed from forge", func(_ *Expected, w *Window) { w.Image.Source = w.ForgeBefore.Source }, Unknown},
		{"stale host sample", func(e *Expected, w *Window) { w.AppBefore.ObservedAt = e.From.Add(-time.Second) }, Unknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e, w := baseline()
			tc.alter(&e, &w)
			if got := Assess(e, w); got != tc.want {
				t.Fatalf("got %s expected %s", got, tc.want)
			}
		})
	}
}
