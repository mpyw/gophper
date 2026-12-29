//declscope:namespace property

package gophper

import (
	"cmp"
	"reflect"
)

// Property adds a property that a Go function computes. get is
//
//	func(this *T[, ctx context.Context]) (V[, error])
//
// PHP code cannot assign to it unless it has a Set.
func (c *Class[T]) Property(name string, get any) *Property {
	c.d.ext.define()
	p := &Property{d: c.d, where: extensionSite(), name: name, get: reflect.ValueOf(get)}
	c.d.props = append(c.d.props, p)
	return p
}

// Property is a property being defined.
type Property struct {
	//declscope:shared
	d *classDef
	//declscope:shared
	where, name string
	typ, doc    string
	//declscope:shared
	get, set reflect.Value
}

// Set lets PHP code assign to the property. fn is
//
//	func(this *T, [ctx context.Context,] value V) [error]
func (p *Property) Set(fn any) *Property {
	p.d.ext.define()
	p.set = reflect.ValueOf(fn)
	return p
}

// Type declares a more exact type than the Go type gives, as Func.Returns.
func (p *Property) Type(typ string) *Property {
	p.d.ext.define()
	p.typ = typ
	return p
}

// Doc sets the text of the doc comment.
func (p *Property) Doc(text string) *Property {
	p.d.ext.define()
	p.doc = text
	return p
}

//declscope:shared
func (l *setLinker) property(w *wireWriter, c *classBound, p *Property) bool {
	what := c.what() + ": property $" + p.name
	if !phpIsName(p.name) {
		l.fail(p.where, what, "not a name PHP can use")
		return false
	}
	get := &Func{ext: c.ext, class: c.classDef, kind: funcKindGet, where: p.where, what: what, name: "$" + p.name + "::get", fn: p.get, returns: p.typ}
	hooks := &wireWriter{}
	g := l.function(hooks, get)
	if g == nil {
		return false
	}
	if g.result == nil {
		l.fail(p.where, what, "the Go function must return a value")
		return false
	}
	count := byte(1)
	if p.set.IsValid() {
		count = 2
		set := &Func{ext: c.ext, class: c.classDef, kind: funcKindSet, where: p.where, what: what + ": Set", name: "$" + p.name + "::set", fn: p.set, params: []string{"value"}}
		if p.typ != "" {
			set.params[0] = p.typ + " $value"
		} else if g.ret.has("null") {
			set.params[0] = "?value"
		}
		s := l.function(hooks, set)
		if s == nil {
			return false
		}
		if s.result != nil {
			l.fail(p.where, what, "the Go function of Set must return nothing, or an error")
			return false
		}
	}
	var doc []string
	if p.doc != "" {
		doc = setDocLines(p.doc)
	}
	if p.typ == "" && g.result.doc != "" {
		if doc != nil {
			doc = append(doc, "")
		}
		doc = append(doc, "@var "+cmp.Or(g.result.retDoc, g.result.doc))
	}
	w.str(p.where)
	w.str(p.name)
	w.str(g.ret.wire())
	w.str(funcDocBlock(doc))
	w.tag(count)
	w.append(hooks)
	return true
}
