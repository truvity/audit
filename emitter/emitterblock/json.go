package emitterblock

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// jsonCodecs are the block's JSON codecs, one under each name connect-go answers JSON with. They come after every other option of the
// handler, so that they are the ones in use.
func codecs() []connect.HandlerOption {
	return []connect.HandlerOption{
		connect.WithCodec(binaryCodec{}),
		connect.WithCodec(jsonCodec{"json"}),
		connect.WithCodec(jsonCodec{"json; charset=utf-8"}),
	}
}

// jsonCodec is the JSON codec of atoom.id/common/codec, which does not export it, but for one thing: a name that the message does not
// declare, or a word that its enum does not, is not dropped. It writes the same bytes, and like that codec the error of Unmarshal
// holds no name and no value of the message.
type jsonCodec struct{ name string }

func (c jsonCodec) Name() string { return c.name }

func (c jsonCodec) Marshal(message any) ([]byte, error) { return c.MarshalAppend(nil, message) }

func (c jsonCodec) MarshalAppend(dst []byte, message any) ([]byte, error) {
	m, ok := message.(proto.Message)
	if !ok {
		return nil, notProto(message)
	}
	return protojson.MarshalOptions{}.MarshalAppend(dst, m)
}

func (c jsonCodec) MarshalStable(message any) ([]byte, error) {
	b, err := c.Marshal(message)
	if err != nil {
		return nil, err
	}
	compacted := bytes.NewBuffer(b[:0])
	if err := json.Compact(compacted, b); err != nil {
		return nil, err
	}
	return compacted.Bytes(), nil
}

func (c jsonCodec) IsBinary() bool { return false }

// Unmarshal reads strictly first. When only a lenient reading takes the text, it holds something that the message does not declare:
// the message is read, and marked where that is, for refuseUnknown to refuse. A codec's own error could not carry the reason and the
// path of a refusal, and would not pass the host's interceptors.
func (c jsonCodec) Unmarshal(data []byte, message any) error {
	m, ok := message.(proto.Message)
	if !ok {
		return notProto(message)
	}
	if len(data) == 0 {
		return errors.New("zero-length payload is not a valid JSON object")
	}
	// The error of the strict reading holds names and words of the request: it is never returned.
	if protojson.Unmarshal(data, m) == nil {
		return nil
	}
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(data, m); err != nil {
		// The error is not wrapped: its text, and whatever would unwrap it, quotes the message.
		return fmt.Errorf("unmarshal into %T: %w", message, invalid(err))
	}
	var value any
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if d.Decode(&value) != nil || !markUnknown(value, m.ProtoReflect()) {
		// Where it is cannot be told: the request as a whole is marked, and is refused all the same.
		mark(m.ProtoReflect())
	}
	return nil
}

// markUnknown marks every message of m whose object in value, the same JSON read without a schema, holds a name that the message does
// not declare or a word that its enum does not. It reports whether it marked one. The depth of value is bounded by encoding/json.
func markUnknown(value any, m protoreflect.Message) bool {
	object, ok := value.(map[string]any)
	if !ok {
		// A null, or a message that JSON writes as something else than an object (a Timestamp).
		return false
	}
	marked := false
	fields := m.Descriptor().Fields()
	for name, v := range object {
		// The two spellings that protojson takes.
		fd := fields.ByJSONName(name)
		if fd == nil {
			fd = fields.ByTextName(name)
		}
		switch {
		case fd == nil:
			mark(m)
			marked = true
		case fd.Enum() != nil && !fd.IsList():
			if word, ok := v.(string); ok && fd.Enum().Values().ByName(protoreflect.Name(word)) == nil {
				mark(m)
				marked = true
			}
		case !m.Has(fd):
		case fd.IsMap():
			entries, ok := v.(map[string]any)
			if !ok || fd.MapKey().Kind() != protoreflect.StringKind || fd.MapValue().Message() == nil {
				continue
			}
			for key, e := range entries {
				k := protoreflect.ValueOfString(key).MapKey()
				if values := m.Get(fd).Map(); values.Has(k) {
					marked = markUnknown(e, values.Get(k).Message()) || marked
				}
			}
		case fd.Message() == nil:
		case fd.IsList():
			elements, _ := v.([]any)
			for i := range min(len(elements), m.Get(fd).List().Len()) {
				marked = markUnknown(elements[i], m.Get(fd).List().Get(i).Message()) || marked
			}
		default:
			marked = markUnknown(v, m.Get(fd).Message()) || marked
		}
	}
	return marked
}

// position finds the line and the column that protojson puts at the start of an error. It is anchored there, so that nothing a
// message holds can be taken for it. protojson writes a space or a no-break space after "proto:".
var position = regexp.MustCompile(`^proto:[ \x{a0}]+(?:syntax error )?\(line ([0-9]+):([0-9]+)\)`)

// invalid is the error for an error of protojson: a fixed text and, where protojson says it, the position.
func invalid(err error) error {
	if at := position.FindStringSubmatch(err.Error()); at != nil {
		return fmt.Errorf("invalid JSON at line %s, column %s", at[1], at[2])
	}
	return errors.New("invalid JSON")
}

func notProto(message any) error { return fmt.Errorf("%T doesn't implement proto.Message", message) }

// binaryCodec is the binary codec of connect-go, which does not export it. It is registered after the host's options, so that a codec
// of theirs, such as the one of codec.IgnoreUnknown, which writes a note of its own into the unknown fields, does not replace it.
type binaryCodec struct{}

func (binaryCodec) Name() string   { return "proto" }
func (binaryCodec) IsBinary() bool { return true }

func (c binaryCodec) Marshal(message any) ([]byte, error) { return c.MarshalAppend(nil, message) }

func (binaryCodec) MarshalAppend(dst []byte, message any) ([]byte, error) {
	m, ok := message.(proto.Message)
	if !ok {
		return nil, notProto(message)
	}
	return proto.MarshalOptions{}.MarshalAppend(dst, m)
}

func (binaryCodec) MarshalStable(message any) ([]byte, error) {
	m, ok := message.(proto.Message)
	if !ok {
		return nil, notProto(message)
	}
	return proto.MarshalOptions{Deterministic: true}.Marshal(m)
}

func (binaryCodec) Unmarshal(data []byte, message any) error {
	m, ok := message.(proto.Message)
	if !ok {
		return notProto(message)
	}
	if err := proto.Unmarshal(data, m); err != nil {
		return fmt.Errorf("unmarshal into %T: %w", message, invalid(err))
	}
	return nil
}
