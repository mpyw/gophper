//declscope:namespace param

package gophper

import (
	"errors"
	"fmt"
	"strings"
)

// paramSpec is one string given to Func.Params.
//
//declscope:shared // extension_func.go binds them to Go parameters
type paramSpec struct {
	name string
	// typ is empty when the Go type decides.
	typ                            phpType
	nullable, ref, dots, sensitive bool
	def                            string
	hasDefault                     bool
}

const paramSensitive = "#[SensitiveParameter]"

// paramParse reads "[#[SensitiveParameter]] [type] [?][&][...][$]name [= default]".
//
//declscope:shared
func paramParse(s string) (paramSpec, error) {
	var p paramSpec
	decl, def, hasDefault := strings.Cut(s, "=")
	decl = strings.TrimSpace(decl)
	if rest, ok := strings.CutPrefix(decl, paramSensitive); ok {
		p.sensitive, decl = true, rest
	} else if strings.HasPrefix(decl, "#[") {
		return p, errors.New("the only attribute a parameter can have is " + paramSensitive)
	}
	if p.hasDefault = hasDefault; hasDefault {
		p.def = strings.TrimSpace(def)
		if p.def == "" {
			return p, errors.New("nothing after =")
		}
		if word, _, _ := strings.Cut(strings.ToLower(p.def), " "); word == "new" {
			return p, errors.New("a default cannot use new; make it null, and fill it in Go")
		}
	}
	words := strings.Fields(decl)
	if len(words) == 0 {
		return p, errors.New("no parameter name")
	}
	name := words[len(words)-1]
	name, p.nullable = strings.CutPrefix(name, "?")
	name, p.ref = strings.CutPrefix(name, "&")
	name, p.dots = strings.CutPrefix(name, "...")
	p.name = strings.TrimPrefix(name, "$")
	if !phpIsName(p.name) || p.name == "this" {
		return p, fmt.Errorf("%q is not a parameter name", p.name)
	}
	if typ := strings.Join(words[:len(words)-1], ""); typ != "" {
		if p.nullable {
			return p, fmt.Errorf("write the ? before the type, as in \"?%s $%s\"", typ, p.name)
		}
		var err error
		if p.typ, err = phpParseType(typ); err != nil {
			return p, err
		}
	} else if p.ref && p.nullable {
		return p, errors.New("a parameter that is only written, \"&" + p.name + "\", has no type to make nullable")
	}
	if p.dots && p.hasDefault {
		return p, errors.New("a variadic parameter cannot have a default")
	}
	return p, nil
}
