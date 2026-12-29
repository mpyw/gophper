//declscope:namespace codec

package gophper

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
)

var codecTimeType = reflect.TypeFor[time.Time]()

func codecTime() *codec {
	return &codec{
		arg: phpType{"DateTimeInterface"}, ret: phpType{"DateTimeImmutable"},
		accepts: func(name string) bool {
			return slices.ContainsFunc([]string{"DateTimeInterface", "DateTime", "DateTimeImmutable"},
				func(s string) bool { return strings.EqualFold(s, name) })
		},
		decode: func(c *callState, r *wireReader, v reflect.Value) error {
			if r.peek() == wirePHP {
				p := codecDecodePHP(c, r)
				if p.kind == wireKindDate {
					v.Set(reflect.ValueOf(p.time))
					return nil
				}
				return &codecMismatch{want: "DateTimeInterface", given: p.name()}
			}
			return &codecMismatch{want: "DateTimeInterface", given: codecSkip(c, r)}
		},
		encode: func(c *callState, w *wireWriter, v reflect.Value) error {
			if c.run == nil {
				return errCodecConstant
			}
			t, _ := v.Interface().(time.Time) // its type
			w.tag(wireTime)
			w.u64(uint64(t.Unix()))
			w.u32(uint32(t.Nanosecond() / 1000))
			w.str(codecZone(t))
			return nil
		},
	}
}

// codecDate reads what follows the class of a date.
func codecDate(r *wireReader) time.Time {
	sec, usec := int64(r.u64()), int64(r.u32())
	zone := r.str()
	loc := time.UTC
	if zone == "" {
		if offset := int(int32(r.u32())); offset != 0 {
			loc = time.FixedZone("", offset)
		}
	} else if l, err := time.LoadLocation(zone); err == nil {
		loc = l
	}
	return time.Unix(sec, usec*1000).In(loc)
}

// codecZone names the zone of t so that PHP finds it, or gives its offset.
// A name such as "JST" of time.FixedZone may mean something else to PHP.
func codecZone(t time.Time) string {
	_, offset := t.Zone()
	name := t.Location().String()
	if name == "UTC" {
		return name
	}
	if strings.Contains(name, "/") {
		if l, err := time.LoadLocation(name); err == nil {
			if _, o := t.In(l).Zone(); o == offset {
				return name
			}
		}
	}
	sign := '+'
	if offset < 0 {
		sign, offset = '-', -offset
	}
	s := fmt.Sprintf("%c%02d:%02d", sign, offset/3600, offset/60%60)
	if offset%60 != 0 {
		s += fmt.Sprintf(":%02d", offset%60)
	}
	return s
}
