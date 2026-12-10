package main

import (
	"fmt"
	"sort"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
)

// descDiff is one difference between the descriptor compiled from the
// .proto file (src) and the one embedded in the generated file (gen).
type descDiff struct {
	entity string // "field User.email", "rpc Users.Get", "file"
	attr   string // "number", "options.deprecated"; empty when the entity is added or removed
	src    string // value in the .proto, or "" when absent
	gen    string // value in the generated code, or "" when absent
	onlyIn string // "src" or "gen" when the whole entity exists on one side
	order  bool   // the same entities in a different order
}

func (d descDiff) format(protoName string) string {
	switch {
	case d.onlyIn == "src":
		return fmt.Sprintf("%s: in %s, not in the generated code", d.entity, protoName)
	case d.onlyIn == "gen":
		return fmt.Sprintf("%s: in the generated code, not in %s", d.entity, protoName)
	case d.order:
		return fmt.Sprintf("%s: %s are in a different order in %s than in the generated code", d.entity, d.attr, protoName)
	}
	return fmt.Sprintf("%s: %s is %s in %s, %s in the generated code", d.entity, d.attr, d.src, protoName, d.gen)
}

// Labels for the descriptor lists that hold named entities.
var entityLabels = map[string]string{
	"message_type": "message",
	"nested_type":  "message",
	"enum_type":    "enum",
	"field":        "field",
	"extension":    "extension",
	"value":        "enum value",
	"service":      "service",
	"method":       "rpc",
	"oneof_decl":   "oneof",
}

func diffDescriptors(src, gen *descriptorpb.FileDescriptorProto) []descDiff {
	var out []descDiff
	diffMessage("file", "", "", src.ProtoReflect(), gen.ProtoReflect(), &out)
	return out
}

// diffMessage compares two messages of the same type. entity names what is
// being compared, scope is the dotted name of the enclosing entity, attr
// the field path inside the entity.
func diffMessage(entity, scope, attr string, a, b protoreflect.Message, out *[]descDiff) {
	fields := a.Descriptor().Fields()
	for i := 0; i < fields.Len(); i++ {
		fd := fields.Get(i)
		name := string(fd.Name())
		path := name
		if attr != "" {
			path = attr + "." + name
		}
		switch {
		case fd.IsList():
			la, lb := a.Get(fd).List(), b.Get(fd).List()
			label, named := entityLabels[name]
			if named && fd.Message() != nil && attr == "" {
				diffNamedList(label, scope, la, lb, entity, out)
				continue
			}
			sa, sb := listString(fd, la), listString(fd, lb)
			if sa != sb {
				*out = append(*out, descDiff{entity: entity, attr: path, src: sa, gen: sb})
			}
		case fd.Message() != nil:
			ha, hb := a.Has(fd), b.Has(fd)
			if !ha && !hb {
				continue
			}
			ma, mb := a.Get(fd).Message(), b.Get(fd).Message()
			diffMessage(entity, scope, path, ma, mb, out)
		default:
			ha, hb := a.Has(fd), b.Has(fd)
			va, vb := a.Get(fd), b.Get(fd)
			if ha == hb && (!ha || va.Equal(vb)) {
				continue
			}
			*out = append(*out, descDiff{entity: entity, attr: path, src: valueString(fd, va, ha), gen: valueString(fd, vb, hb)})
		}
	}
	ua, ub := unknownString(a.GetUnknown()), unknownString(b.GetUnknown())
	if ua != ub {
		p := "unrecognized options"
		if attr != "" {
			p = attr + " (custom options)"
		}
		*out = append(*out, descDiff{entity: entity, attr: p, src: ua, gen: ub})
	}
}

// diffNamedList matches entities by name, reports the ones on one side
// only, recurses into the rest, and reports a change of order.
func diffNamedList(label, scope string, la, lb protoreflect.List, parent string, out *[]descDiff) {
	idx := func(l protoreflect.List) ([]string, map[string]protoreflect.Message) {
		var names []string
		m := map[string]protoreflect.Message{}
		for i := 0; i < l.Len(); i++ {
			msg := l.Get(i).Message()
			n := msg.Get(msg.Descriptor().Fields().ByName("name")).String()
			names = append(names, n)
			m[n] = msg
		}
		return names, m
	}
	na, ma := idx(la)
	nb, mb := idx(lb)
	full := func(n string) string {
		if scope == "" {
			return n
		}
		return scope + "." + n
	}
	var common []string
	for _, n := range na {
		if mb[n] == nil {
			*out = append(*out, descDiff{entity: describe(label, full(n), ma[n]), onlyIn: "src"})
		} else {
			common = append(common, n)
		}
	}
	for _, n := range nb {
		if ma[n] == nil {
			*out = append(*out, descDiff{entity: describe(label, full(n), mb[n]), onlyIn: "gen"})
		}
	}
	for _, n := range common {
		diffMessage(label+" "+full(n), full(n), "", ma[n], mb[n], out)
	}
	var orderA, orderB []string
	for _, n := range na {
		if mb[n] != nil {
			orderA = append(orderA, n)
		}
	}
	for _, n := range nb {
		if ma[n] != nil {
			orderB = append(orderB, n)
		}
	}
	if strings.Join(orderA, ",") != strings.Join(orderB, ",") {
		*out = append(*out, descDiff{entity: parent, attr: plural(label), order: true})
	}
}

func plural(label string) string {
	switch label {
	case "enum value":
		return "enum values"
	case "rpc":
		return "rpcs"
	}
	return label + "s"
}

// describe names an entity, with its number for fields and values.
func describe(label, name string, m protoreflect.Message) string {
	f := m.Descriptor().Fields().ByName("number")
	if f != nil && m.Has(f) {
		return fmt.Sprintf("%s %s = %d", label, name, m.Get(f).Int())
	}
	return label + " " + name
}

func valueString(fd protoreflect.FieldDescriptor, v protoreflect.Value, has bool) string {
	if !has {
		return "unset"
	}
	switch fd.Kind() {
	case protoreflect.EnumKind:
		ev := fd.Enum().Values().ByNumber(v.Enum())
		if ev == nil {
			return fmt.Sprint(v.Enum())
		}
		s := string(ev.Name())
		for _, p := range []string{"TYPE_", "LABEL_"} {
			if strings.HasPrefix(s, p) && (fd.Name() == "type" || fd.Name() == "label") {
				return strings.ToLower(strings.TrimPrefix(s, p))
			}
		}
		return s
	case protoreflect.StringKind:
		s := v.String()
		if fd.Name() == "type_name" || fd.Name() == "input_type" || fd.Name() == "output_type" || fd.Name() == "extendee" {
			s = strings.TrimPrefix(s, ".")
		}
		return fmt.Sprintf("%q", s)
	case protoreflect.BytesKind:
		return fmt.Sprintf("%q", v.Bytes())
	}
	return v.String()
}

func listString(fd protoreflect.FieldDescriptor, l protoreflect.List) string {
	var parts []string
	for i := 0; i < l.Len(); i++ {
		v := l.Get(i)
		if fd.Message() != nil {
			parts = append(parts, messageString(v.Message()))
			continue
		}
		parts = append(parts, valueString(fd, v, true))
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// messageString prints small messages such as reserved ranges.
func messageString(m protoreflect.Message) string {
	if r, ok := m.Interface().(*descriptorpb.DescriptorProto_ReservedRange); ok {
		return fmt.Sprintf("%d to %d", r.GetStart(), r.GetEnd()-1)
	}
	if r, ok := m.Interface().(*descriptorpb.EnumDescriptorProto_EnumReservedRange); ok {
		return fmt.Sprintf("%d to %d", r.GetStart(), r.GetEnd())
	}
	if r, ok := m.Interface().(*descriptorpb.DescriptorProto_ExtensionRange); ok {
		return fmt.Sprintf("%d to %d", r.GetStart(), r.GetEnd()-1)
	}
	var parts []string
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		if fd.IsList() || fd.IsMap() || fd.Message() != nil {
			parts = append(parts, string(fd.Name())+": ...")
		} else {
			parts = append(parts, string(fd.Name())+": "+valueString(fd, v, true))
		}
		return true
	})
	sort.Strings(parts)
	return "{" + strings.Join(parts, ", ") + "}"
}

// unknownString prints unknown fields (custom options) in a canonical
// form: fields sorted by number (repeated ones keep their order), and
// nested messages printed the same way, because protoc and protocompile
// encode the fields of an option message in different orders.
func unknownString(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	if s, ok := canonical(b, 0); ok {
		return s
	}
	return fmt.Sprintf("%x", b)
}

func canonical(b []byte, depth int) (string, bool) {
	type field struct {
		num protowire.Number
		s   string
	}
	var fields []field
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return "", false
		}
		m := protowire.ConsumeFieldValue(num, typ, b[n:])
		if m < 0 {
			return "", false
		}
		val := b[n : n+m]
		s := fmt.Sprintf("%x", val)
		if typ == protowire.BytesType && depth < 8 {
			if inner, k := protowire.ConsumeBytes(val); k > 0 && len(inner) > 0 {
				if c, ok := canonical(inner, depth+1); ok {
					s = "{" + c + "}"
				}
			}
		}
		fields = append(fields, field{num, fmt.Sprintf("%d=%s", num, s)})
		b = b[n+m:]
	}
	sort.SliceStable(fields, func(i, j int) bool { return fields[i].num < fields[j].num })
	parts := make([]string, len(fields))
	for i, f := range fields {
		parts[i] = f.s
	}
	return strings.Join(parts, " "), true
}
