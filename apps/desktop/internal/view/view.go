// Package view turns the core's snapshot (apps/desktop/port) into what the
// desktop client's pages show: which texts, which colors, which controls are
// enabled and what each control does. It is pure logic over port values and
// the standard library, so that every combination of states can be tested
// without a window.
//
// It never holds wording or color values. Texts are keys of the client's
// message catalog ("domain.page.element", docs/design/10-ui-ux.md section
// 3.10) with their arguments, and colors are the semantic names of the
// client tokens (section 2.2.1). The interface translates both.
//
// What a single snapshot cannot tell (the name of an allocation that has
// just been revoked, how long each connecting step took, which banners the
// user dismissed) is kept by the caller in a Recall, which Remember updates
// from each new snapshot.
package view

import (
	"sort"
	"time"
)

// Text is a message key and its arguments. An argument is a string, an int
// or another Text (translated first).
type Text struct {
	Key  string
	Args map[string]any
}

// T returns a Text without arguments.
func T(key string) Text { return Text{Key: key} }

// TA returns a Text with arguments given as name, value pairs.
func TA(key string, pairs ...any) Text {
	args := make(map[string]any, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		args[pairs[i].(string)] = pairs[i+1]
	}
	return Text{Key: key, Args: args}
}

// IsZero reports whether no text is set.
func (t Text) IsZero() bool { return t.Key == "" }

// Tone is a semantic color of the client tokens (2.2.1).
type Tone string

const (
	ToneNeutral Tone = "neutral"
	ToneAccent  Tone = "accent"
	ToneSuccess Tone = "success"
	ToneWarning Tone = "warning"
	ToneDanger  Tone = "danger"
	// ToneMuted is secondary text ("muted").
	ToneMuted Tone = "muted"
	// ToneDefault is body text ("fg").
	ToneDefault Tone = "fg"
)

// Motion is how the connect button's ring moves (3.3).
type Motion string

const (
	MotionStatic Motion = "static"
	MotionSpin   Motion = "spin"
	MotionGlow   Motion = "glow"
	MotionPulse  Motion = "pulse"
)

// Keys returns every message key this package can produce, sorted. The
// interface's catalogs must translate all of them.
func Keys() []string {
	set := map[string]bool{}
	for _, k := range staticKeys {
		set[k] = true
	}
	for _, table := range []map[string]string{errorKeys, problemTitleKeys, problemBodyKeys, endReasonKeys, stepKeys, diagNameKeys, diagNoteKeys, modeKeys, methodKeys, helperKeys, ipTypeKeys} {
		for _, k := range table {
			set[k] = true
		}
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// clock is a duration since a time, or zero when the time is zero.
func since(at, now time.Time) time.Duration {
	if at.IsZero() || now.Before(at) {
		return 0
	}
	return now.Sub(at)
}
