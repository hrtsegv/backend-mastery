// Command schemalab changes the schema of an event in eight ways. For every change, it lets
// the old program read the new event and the new program read the old event, as JSON and as
// Protocol Buffers. The interesting answers are the ones without an error.
//
//	go run ./14-messaging/schemalab      # 1 s, no server needed
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"reflect"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
)

type field struct {
	name   string
	number int32
	kind   string // "int64", "string" or "status"
}

// A version is a schema, the known values of the status, and one order written in it.
type version struct {
	fields []field
	status []string
	values map[string]any
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func base() version {
	return version{
		fields: []field{{"id", 1, "int64"}, {"customer", 2, "string"}, {"amount", 3, "int64"}, {"status", 4, "status"}},
		status: []string{"unknown", "new", "paid"},
		values: map[string]any{"id": int64(4711), "customer": "ana", "amount": int64(1250), "status": "paid"},
	}
}

func main() {
	changes := []struct {
		name string
		f    func(v *version)
	}{
		{"add a field: currency", func(v *version) {
			v.fields = append(v.fields, field{"currency", 5, "string"})
			v.values["currency"] = "EUR"
		}},
		{"remove a field: customer", func(v *version) { v.fields = slices.Delete(v.fields, 1, 2) }},
		{"rename: amount becomes amount_cents", func(v *version) {
			v.fields[2].name = "amount_cents"
			v.values["amount_cents"] = int64(1250)
		}},
		{"other type: amount becomes text", func(v *version) { v.fields[2].kind = "string"; v.values["amount"] = "12.50" }},
		{"other unit: amount in euros", func(v *version) { v.values["amount"] = int64(12) }},
		{"remove amount, use its number for points", func(v *version) {
			v.fields[2] = field{"points", 3, "int64"}
			v.values["points"] = int64(3)
		}},
		{"new status: refunded", func(v *version) { v.status = append(v.status, "refunded"); v.values["status"] = "refunded" }},
		{"expand: both amount and amount_cents", func(v *version) {
			v.fields = append(v.fields, field{"amount_cents", 5, "int64"})
			v.values["amount_cents"] = int64(1250)
		}},
	}
	fmt.Println("1. What does a reader see?")
	fmt.Printf("   %-41s %-31s %s\n", "", "JSON", "Protocol Buffers")
	fmt.Printf("   %-41s %-15s %-15s %-15s %s\n", "", "old program,", "new program,", "old program,", "new program,")
	fmt.Printf("   %-41s %-15s %-15s %-15s %s\n", "", "new event", "old event", "new event", "old event")
	for _, c := range changes {
		before, after := base(), base()
		c.f(&after)
		fmt.Printf("   %-41s %-15s %-15s %-15s %s\n", c.name, viaJSON(after, before), viaJSON(before, after), viaProto(after, before), viaProto(before, after))
	}
	through()
}

// verdict compares what a program has read with the same order in its own schema. "empty"
// means that a field has its zero value, although the order has a value for it.
func verdict(v version, got map[string]any) string {
	var bad []string
	for _, f := range v.fields {
		g, want := got[f.name], v.values[f.name]
		switch {
		case f.kind == "status" && !slices.Contains(v.status, g.(string)):
			bad = append(bad, "unknown value")
		case f.kind == "status" || g == want:
		case g == any("") || g == any(int64(0)):
			bad = append(bad, "empty")
		default:
			bad = append(bad, "WRONG")
		}
	}
	if bad == nil {
		return "fine"
	}
	return strings.Join(bad, ", ")
}

// structFor is what a Go programmer would write by hand: a struct with JSON tags.
func structFor(v version) reflect.Type {
	var fs []reflect.StructField
	for _, f := range v.fields {
		t := reflect.TypeFor[string]()
		if f.kind == "int64" {
			t = reflect.TypeFor[int64]()
		}
		fs = append(fs, reflect.StructField{Name: "F" + f.name, Type: t, Tag: reflect.StructTag(`json:"` + f.name + `"`)})
	}
	return reflect.StructOf(fs)
}

func writeJSON(v version) []byte {
	s := reflect.New(structFor(v)).Elem()
	for i, f := range v.fields {
		s.Field(i).Set(reflect.ValueOf(v.values[f.name]))
	}
	b, err := json.Marshal(s.Interface())
	check(err)
	return b
}

func viaJSON(from, to version) string {
	s := reflect.New(structFor(to))
	if err := json.Unmarshal(writeJSON(from), s.Interface()); err != nil {
		return "error"
	}
	got := map[string]any{}
	for i, f := range to.fields {
		got[f.name] = s.Elem().Field(i).Interface()
	}
	return verdict(to, got)
}

func descriptor(v version) protoreflect.MessageDescriptor {
	enum := &descriptorpb.EnumDescriptorProto{Name: proto.String("Status")}
	for i, s := range v.status {
		enum.Value = append(enum.Value, &descriptorpb.EnumValueDescriptorProto{Name: proto.String(s), Number: proto.Int32(int32(i))})
	}
	m := &descriptorpb.DescriptorProto{Name: proto.String("Order")}
	for _, f := range v.fields {
		d := &descriptorpb.FieldDescriptorProto{Name: proto.String(f.name), Number: proto.Int32(f.number), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum()}
		switch f.kind {
		case "int64":
			d.Type = descriptorpb.FieldDescriptorProto_TYPE_INT64.Enum()
		case "string":
			d.Type = descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum()
		default:
			d.Type, d.TypeName = descriptorpb.FieldDescriptorProto_TYPE_ENUM.Enum(), proto.String(".shop.Status")
		}
		m.Field = append(m.Field, d)
	}
	file, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{Name: proto.String("order.proto"), Package: proto.String("shop"), Syntax: proto.String("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{m}, EnumType: []*descriptorpb.EnumDescriptorProto{enum}}, nil)
	check(err)
	return file.Messages().ByName("Order")
}

func writeProto(v version) []byte {
	d := descriptor(v)
	m := dynamicpb.NewMessage(d)
	for _, f := range v.fields {
		fd := d.Fields().ByName(protoreflect.Name(f.name))
		if f.kind == "status" {
			m.Set(fd, protoreflect.ValueOfEnum(protoreflect.EnumNumber(slices.Index(v.status, v.values["status"].(string)))))
		} else {
			m.Set(fd, protoreflect.ValueOf(v.values[f.name]))
		}
	}
	b, err := proto.Marshal(m)
	check(err)
	return b
}

func viaProto(from, to version) string {
	m := dynamicpb.NewMessage(descriptor(to))
	if err := proto.Unmarshal(writeProto(from), m); err != nil {
		return "error"
	}
	got := map[string]any{}
	for _, f := range to.fields {
		x := m.Get(m.Descriptor().Fields().ByName(protoreflect.Name(f.name)))
		got[f.name] = x.Interface()
		if f.kind == "status" {
			got[f.name] = fmt.Sprint("number ", x.Enum())
			if int(x.Enum()) < len(to.status) {
				got[f.name] = to.status[x.Enum()]
			}
		}
	}
	return verdict(to, got)
}

// through: a program with the old schema reads a new event, changes the status, and sends
// the event on. Is the field that it doesn't know still there?
func through() {
	fmt.Println("\n2. An old program reads a new event (with currency), changes the status, and sends it on")
	before, after := base(), base()
	after.fields = append(after.fields, field{"currency", 5, "string"})
	after.values["currency"] = "EUR"

	s := reflect.New(structFor(before))
	check(json.Unmarshal(writeJSON(after), s.Interface()))
	out, err := json.Marshal(s.Elem().Interface())
	check(err)
	fmt.Printf("   JSON with a struct: currency still there: %v\n", strings.Contains(string(out), "EUR"))

	m := dynamicpb.NewMessage(descriptor(before))
	check(proto.Unmarshal(writeProto(after), m))
	b, err := proto.Marshal(m)
	check(err)
	n := dynamicpb.NewMessage(descriptor(after))
	check(proto.Unmarshal(b, n))
	fmt.Printf("   Protocol Buffers:   currency still there: %v\n", n.Get(n.Descriptor().Fields().ByName("currency")).String() == "EUR")
	fmt.Printf("   size of the event: %d bytes as JSON, %d bytes as Protocol Buffers\n", len(writeJSON(after)), len(writeProto(after)))
}
