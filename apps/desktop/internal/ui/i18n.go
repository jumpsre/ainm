package ui

import (
	"fmt"
	"strings"

	"github.com/jumpsre/ainm/apps/desktop/internal/view"
)

// catalogs are the message catalogs by language. Every key internal/view
// can produce and every key this package uses is in both (tested).
var catalogs = map[string]map[string]string{"zh": zh, "en": en}

// translate renders a text: its message with {name} replaced by the
// arguments, a Text argument translated first. A missing key shows the key,
// which the catalog tests prevent.
func translate(lang string, t view.Text) string {
	cat := catalogs[lang]
	if cat == nil {
		cat = zh
	}
	msg, ok := cat[t.Key]
	if !ok {
		return t.Key
	}
	if len(t.Args) == 0 {
		return msg
	}
	var b strings.Builder
	for {
		i := strings.IndexByte(msg, '{')
		if i < 0 {
			b.WriteString(msg)
			break
		}
		j := strings.IndexByte(msg[i:], '}')
		if j < 0 {
			b.WriteString(msg)
			break
		}
		b.WriteString(msg[:i])
		name := msg[i+1 : i+j]
		switch v := t.Args[name].(type) {
		case view.Text:
			b.WriteString(translate(lang, v))
		case nil:
			b.WriteString("{" + name + "}")
		default:
			b.WriteString(fmt.Sprint(v))
		}
		msg = msg[i+j+1:]
	}
	return b.String()
}

// tr translates a key of this package without arguments.
func (a *App) tr(key string) string { return translate(a.lang, view.T(key)) }

// trf translates a key with name, value pairs.
func (a *App) trf(key string, pairs ...any) string { return translate(a.lang, view.TA(key, pairs...)) }
