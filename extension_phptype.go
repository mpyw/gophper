//declscope:namespace php

package gophper

import (
	"fmt"
	"slices"
	"strings"
)

// phpType is a PHP type as a union of names, in the order written. Built-in
// names are in lower case. Nil means no type.
//
//declscope:shared
type phpType []string

// phpBuiltinTypes are the names that are not classes.
//
//declscope:shared
var phpBuiltinTypes = []string{"null", "bool", "false", "true", "int", "float", "string", "array", "object", "callable", "iterable", "mixed", "void", "self"}

// phpReservedNames cannot name a class.
//
//declscope:shared
var phpReservedNames = append([]string{"never", "static", "parent", "resource"}, phpBuiltinTypes...)

// phpParseType reads "?T" and "A|B|null".
//
//declscope:shared // Func.Returns and Property.Type take one
func phpParseType(s string) (phpType, error) {
	rest, nullable := strings.CutPrefix(strings.ReplaceAll(s, " ", ""), "?")
	var t phpType
	for _, name := range strings.Split(rest, "|") {
		lower := strings.ToLower(name)
		switch {
		case slices.Contains(phpBuiltinTypes, lower):
			name = lower
		case strings.ContainsAny(name, "&()"):
			return nil, fmt.Errorf("%s: intersection types are not supported", s)
		case lower == "never" || lower == "static" || lower == "resource" || lower == "parent":
			return nil, fmt.Errorf("%s: %s is not supported", s, lower)
		case strings.HasPrefix(name, `\`):
			return nil, fmt.Errorf("%s: write class names without the leading \\", s)
		case !phpIsQualifiedName(name):
			return nil, fmt.Errorf("%q is not a PHP type", s)
		}
		if slices.ContainsFunc(t, func(have string) bool { return strings.EqualFold(have, name) }) {
			return nil, fmt.Errorf("%s: %s is there twice", s, name)
		}
		t = append(t, name)
	}
	if len(t) > 1 || nullable {
		for _, alone := range []string{"mixed", "void"} {
			if slices.Contains(t, alone) {
				return nil, fmt.Errorf("%s: %s stands alone", s, alone)
			}
		}
	}
	if slices.Contains(t, "bool") && (slices.Contains(t, "false") || slices.Contains(t, "true")) {
		return nil, fmt.Errorf("%s: bool includes true and false", s)
	}
	if nullable {
		if len(t) > 1 || t[0] == "null" {
			return nil, fmt.Errorf("%s: ? goes before a single type; add |null instead", s)
		}
		t = append(t, "null")
	}
	return t, nil
}

//declscope:shared
func (t phpType) has(name string) bool { return slices.Contains(t, name) }

// orNull adds null. mixed has it, and no type stays so.
//
//declscope:shared
func (t phpType) orNull() phpType {
	if t == nil || t.has("null") || t.has("mixed") {
		return t
	}
	return append(slices.Clone(t), "null")
}

// wire is the form the guest reads.
//
//declscope:shared
func (t phpType) wire() string { return strings.Join(t, "|") }

// String is the form PHP shows.
func (t phpType) String() string {
	if len(t) == 2 && t[1] == "null" {
		return "?" + t[0]
	}
	return strings.Join(t, "|")
}

// phpIsName reports whether s is an identifier in PHP.
//
//declscope:shared // every definition with a name checks it
func phpIsName(s string) bool {
	for i, c := range []byte(s) {
		letter := c == '_' || c >= 0x80 || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
		if !letter && (i == 0 || c < '0' || c > '9') {
			return false
		}
	}
	return s != ""
}

// phpKeywords cannot name a class, a function or a constant.
var phpKeywords = strings.Fields(`__halt_compiler abstract and array as break callable case catch class clone const continue
	declare default do echo else elseif empty enddeclare endfor endforeach endif endswitch endwhile eval exit die extends final
	finally fn for foreach function global goto if implements include include_once instanceof insteadof interface isset list
	match namespace new or print private protected public readonly require require_once return static switch throw trait try
	unset use var while xor yield __class__ __dir__ __file__ __function__ __line__ __method__ __namespace__ __trait__ __property__`)

// phpCanName reports whether PHP code could give the name to a class, a
// function or a constant, in a namespace or not. reserved are more names
// that it could not.
//
//declscope:shared
func phpCanName(s string, reserved ...string) bool {
	last := strings.ToLower(s[strings.LastIndexByte(s, '\\')+1:])
	return phpIsQualifiedName(s) && !slices.Contains(phpKeywords, last) && !slices.Contains(reserved, last)
}

// phpIsQualifiedName is phpIsName for a name that may have a namespace.
//
//declscope:shared
func phpIsQualifiedName(s string) bool {
	for _, part := range strings.Split(s, `\`) {
		if !phpIsName(part) {
			return false
		}
	}
	return true
}
