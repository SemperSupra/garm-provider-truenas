// Package r0synthetic models sanitized, source-independent readback comparisons.
// This is an offline RDT&E reference, not a native collector or release authority.
package r0synthetic

import (
	"sort"
	"strings"
	"regexp"
	"time"
)

type Verdict string

const (
	Unknown            Verdict = "UNKNOWN"
	IdentityConflict   Verdict = "IDENTITY_CONFLICT"
	ObservationChanged Verdict = "OBSERVATION_CHANGED"
	ConfigurationDrift Verdict = "CONFIGURATION_DRIFT"
	AgreementOnly      Verdict = "SYNTHETIC_AGREEMENT_NOT_RELEASE_APPROVAL"
)

type Label struct{ Name, Kind string }

var immutableDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}// Package r0synthetic models sanitized, source-independent readback comparisons.
// This is an offline RDT&E reference, not a native collector or release authority.
package r0synthetic

import (
	"sort"
	"strings"
	"regexp"
	"time"
)

type Verdict string

const (
	Unknown            Verdict = "UNKNOWN"
	IdentityConflict   Verdict = "IDENTITY_CONFLICT"
	ObservationChanged Verdict = "OBSERVATION_CHANGED"
	ConfigurationDrift Verdict = "CONFIGURATION_DRIFT"
	AgreementOnly      Verdict = "SYNTHETIC_AGREEMENT_NOT_RELEASE_APPROVAL"
)

)

type Expected struct {
	Repository, ControllerID, ForgeID, AppID, ScaleSetName string
	ImmutableImage, Provider, Flavor                        string
	From, Until                                            time.Time
}

type Sample struct {
	Source, Repository, ResourceID, Name string
	ObservedAt                           time.Time
	Available, Complete                  bool
	ControllerForgeID, Provider, Flavor  string
	Capacity, MinIdle                    int
	Enabled                              bool
	Labels                               []Label
	ContainerID, ImageDigest, State      string
}

type Window struct {
	ControllerBefore, ControllerAfter Sample
	ForgeBefore, ForgeAfter           Sample
	AppBefore, Image, AppAfter        Sample
}

func valid(e Expected, v Sample) bool {
	return v.Available && v.Complete && v.Source != "" && v.Repository == e.Repository &&
		!v.ObservedAt.IsZero() && !v.ObservedAt.Before(e.From) && !v.ObservedAt.After(e.Until)
}

func labels(ls []Label) ([]string, bool) {
	if ls == nil {
		return nil, false
	}
	out := make([]string, 0, len(ls))
	seen := map[string]bool{}
	for _, l := range ls {
		if l.Name == "" || l.Kind == "" {
			return nil, false
		}
		key := l.Kind + ":" + l.Name
		if seen[key] {
			return nil, false
		}
		seen[key] = true
		out = append(out, key)
	}
	sort.Strings(out)
	return out, true
}

// Assess only compares synthetic, caller-asserted observations. The same-host
// App and image readings do not establish independently authenticated trust.
func Assess(e Expected, w Window) Verdict {
	if e.Repository == "" || e.ControllerID == "" || e.ForgeID == "" || e.AppID == "" ||
		e.ScaleSetName == "" || e.Provider == "" || e.Flavor == "" ||
		!immutableDigest.MatchString(e.ImmutableImage) || e.From.IsZero() || !e.Until.After(e.From) ||
		e.Until.Sub(e.From) > 5*time.Minute {
		return Unknown
	}
	all := []Sample{w.ControllerBefore, w.ForgeBefore, w.AppBefore, w.Image, w.AppAfter, w.ControllerAfter, w.ForgeAfter}
	for _, v := range all {
		if !valid(e, v) {
			return Unknown
		}
	}
	if w.ControllerBefore.Source != w.ControllerAfter.Source || w.ForgeBefore.Source != w.ForgeAfter.Source ||
		w.AppBefore.Source != w.AppAfter.Source ||
		w.ControllerBefore.Source == w.ForgeBefore.Source || w.ControllerBefore.Source == w.AppBefore.Source ||
		w.ForgeBefore.Source == w.AppBefore.Source || w.Image.Source == w.AppBefore.Source ||
		w.Image.Source == w.ControllerBefore.Source || w.Image.Source == w.ForgeBefore.Source {
		return Unknown
	}
	if w.ControllerBefore.ResourceID != e.ControllerID || w.ControllerAfter.ResourceID != e.ControllerID ||
		w.ControllerBefore.ControllerForgeID != e.ForgeID || w.ControllerAfter.ControllerForgeID != e.ForgeID ||
		w.ForgeBefore.ResourceID != e.ForgeID || w.ForgeAfter.ResourceID != e.ForgeID ||
		w.AppBefore.ResourceID != e.AppID || w.AppAfter.ResourceID != e.AppID ||
		w.Image.ResourceID != w.AppBefore.ContainerID ||
		w.ControllerBefore.Name != e.ScaleSetName || w.ControllerAfter.Name != e.ScaleSetName ||
		w.ForgeBefore.Name != e.ScaleSetName || w.ForgeAfter.Name != e.ScaleSetName {
		return IdentityConflict
	}
	if w.ControllerBefore.ObservedAt.After(w.AppBefore.ObservedAt) || w.ForgeBefore.ObservedAt.After(w.AppBefore.ObservedAt) ||
		w.Image.ObservedAt.Before(w.AppBefore.ObservedAt) || w.Image.ObservedAt.After(w.AppAfter.ObservedAt) ||
		w.ControllerAfter.ObservedAt.Before(w.AppAfter.ObservedAt) || w.ForgeAfter.ObservedAt.Before(w.AppAfter.ObservedAt) {
		return ObservationChanged
	}
	before, ok1 := labels(w.ForgeBefore.Labels)
	after, ok2 := labels(w.ForgeAfter.Labels)
	if !ok1 || !ok2 || w.AppBefore.ContainerID == "" || w.AppAfter.ContainerID == "" || w.Image.ImageDigest == "" {
		return Unknown
	}
	if w.ControllerBefore.Provider != w.ControllerAfter.Provider || w.ControllerBefore.Flavor != w.ControllerAfter.Flavor ||
		w.ControllerBefore.Capacity != w.ControllerAfter.Capacity || w.ControllerBefore.MinIdle != w.ControllerAfter.MinIdle ||
		w.ControllerBefore.Enabled != w.ControllerAfter.Enabled ||
		strings.Join(before, "|") != strings.Join(after, "|") ||
		w.AppBefore.State != w.AppAfter.State || w.AppBefore.ContainerID != w.AppAfter.ContainerID {
		return ObservationChanged
	}
	systemLabel := "System:" + e.ScaleSetName
	found := false
	for _, v := range before {
		if v == systemLabel {
			found = true
		}
	}
	if !found || w.ControllerBefore.Provider != e.Provider || w.ControllerBefore.Flavor != e.Flavor ||
		!w.ControllerBefore.Enabled || w.ControllerBefore.Capacity != 1 || w.ControllerBefore.MinIdle != 0 ||
		w.AppBefore.State != "RUNNING" || w.Image.ImageDigest != e.ImmutableImage {
		return ConfigurationDrift
	}
	return AgreementOnly
}
