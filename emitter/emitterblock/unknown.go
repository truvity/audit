package emitterblock

import (
	"context"
	"strconv"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"atoom.id/common/refusal"
)

// refuseUnknown refuses a request that holds a field that this version of the contract does not declare, before the host's rules see
// the call and before anything is sent or counted. A caller of a newer version would otherwise lose what the field says and be told
// that the call succeeded.
//
// In the binary form the field is in the message's unknown fields. In JSON the codec (jsonCodec) puts a mark there, so that the one
// check answers for both forms.
func refuseUnknown() connect.Interceptor {
	return connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			if m, ok := req.Any().(proto.Message); ok {
				if path, found := unknownIn(m.ProtoReflect(), ""); found {
					return nil, refusal.New(connect.CodeInvalidArgument, ReasonUnknownField, path)
				}
			}
			return next(ctx, req)
		}
	})
}

// unknownIn reports whether m, at path, or a message in it holds an unknown field, and the path of the message that holds it: the
// names that the contract declares and the positions in lists, never the unknown name or number. The key of a map is the caller's, so
// the path of anything in a map's value ends at the map with "*".
//
// The walk is bounded: the handler reads at most MaxRequestBytes (or the host's own limit), and the decoders of both forms refuse a
// message nested deeper than protobuf's limit of 10000 (protowire.DefaultRecursionLimit), which bounds the recursion here.
func unknownIn(m protoreflect.Message, path string) (string, bool) {
	if len(m.GetUnknown()) > 0 {
		return path, true
	}
	fields := m.Descriptor().Fields()
	for i := range fields.Len() {
		fd := fields.Get(i)
		if fd.Message() == nil || !m.Has(fd) {
			continue
		}
		at := string(fd.Name())
		if path != "" {
			at = path + "." + at
		}
		switch v := m.Get(fd); {
		case fd.IsMap():
			if fd.MapValue().Message() == nil {
				continue
			}
			found := false
			v.Map().Range(func(_ protoreflect.MapKey, e protoreflect.Value) bool {
				_, found = unknownIn(e.Message(), "")
				return !found
			})
			if found {
				return at + ".*", true
			}
		case fd.IsList():
			for j := range v.List().Len() {
				if p, found := unknownIn(v.List().Get(j).Message(), at+"["+strconv.Itoa(j)+"]"); found {
					return p, true
				}
			}
		default:
			if p, found := unknownIn(v.Message(), at); found {
				return p, true
			}
		}
	}
	return "", false
}

// mark makes m a message that holds an unknown field. Its number is the largest there is, which no message of the contract declares.
func mark(m protoreflect.Message) {
	m.SetUnknown(protowire.AppendVarint(protowire.AppendTag(nil, protowire.MaxValidNumber, protowire.VarintType), 1))
}
