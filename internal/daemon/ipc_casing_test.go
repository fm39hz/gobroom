package daemon

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/fm39hz/gobroom/internal/control"
)

// Every control result is camelCase, whatever Go type happens to carry it.
func TestControlResultsUseCamelCaseKeys(t *testing.T) {
	marshaler := reflect.TypeFor[json.Marshaler]()
	seen := map[reflect.Type]bool{}
	var walk func(reflect.Type)
	walk = func(typ reflect.Type) {
		switch typ.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
			walk(typ.Elem())
			return
		case reflect.Struct:
		default:
			return
		}
		if seen[typ] || typ == reflect.TypeFor[time.Time]() || typ.Implements(marshaler) || reflect.PointerTo(typ).Implements(marshaler) {
			return
		}
		seen[typ] = true
		for field := range typ.Fields() {
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if name == "-" || !field.IsExported() && !field.Anonymous {
				continue
			}
			if name == "" && !field.Anonymous {
				name = field.Name
			}
			if name != "" && !unicode.IsLower(rune(name[0])) {
				t.Errorf("%s.%s is sent as %q", typ, field.Name, name)
			}
			walk(field.Type)
		}
	}
	for _, method := range control.Methods() {
		walk(method.Params)
		walk(method.Result)
	}
	walk(reflect.TypeFor[control.NetworkProfile]())
}
