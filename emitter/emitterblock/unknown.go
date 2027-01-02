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

// A request that holds a field that this version of the contract does not declare is refused by the block with its own reason and path,
// before the host's rules see the call and before anything is sent or counted. A caller of a newer version would otherwise lose what
// the field says and be told that the call succeeded.
//
// In the binary form the field is in the message's unknown fields, or is an enum number that the enum does not have. In JSON the codec
// (jsonCodec) puts a mark into the unknown fields, so that the one check answers for both forms.
//
// atoom's codec.HandlerOptions refuses such a request too, with a reason (unknown_name) that is not in the contract of this service.
// So the check is in two interceptors: setAsideUnknown runs before atoom's, notes where the field is and takes it out of the message;
// refuseUnknown runs after atoom's reporting interceptor, which therefore sees the block's refusal, and refuses.

// foundKey is the context key of the path that setAsideUnknown noted.
type foundKey struct{}

func setAsideUnknown() connect.Interceptor {
	return connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			if m, ok := req.Any().(proto.Message); ok && !req.Spec().IsClient {
				if path, found := unknownIn(m.ProtoReflect(), ""); found {
					setAside(m.ProtoReflect())
					ctx = context.WithValue(ctx, foundKey{}, path)
				}
			}
			return next(ctx, req)
		}
	})
}

func refuseUnknown() connect.Interceptor {
	return connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			if path, found := ctx.Value(foundKey{}).(string); found {
				return nil, refusal.New(connect.CodeInvalidArgument, ReasonUnknownField, path)
			}
			return next(ctx, req)
		}
	})
}

// setAside removes from m, and from every message in it, the unknown fields and the enum numbers that are not declared. The request is
// refused all the same: this only keeps another check from refusing it first.
func setAside(m protoreflect.Message) {
	m.SetUnknown(nil)
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		switch {
		case undeclaredEnum(fd, v):
			m.Clear(fd)
		case fd.IsMap():
			if fd.MapValue().Message() != nil {
				v.Map().Range(func(_ protoreflect.MapKey, e protoreflect.Value) bool {
					setAside(e.Message())
					return true
				})
			}
		case fd.Message() == nil:
		case fd.IsList():
			for j := range v.List().Len() {
				setAside(v.List().Get(j).Message())
			}
		default:
			setAside(v.Message())
		}
		return true
	})
}

// undeclaredEnum reports whether v, the value of fd, is a number that its enum does not have. The contract has no list and no map of
// enums.
func undeclaredEnum(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
	return fd.Kind() == protoreflect.EnumKind && !fd.IsList() && !fd.IsMap() && fd.Enum().Values().ByNumber(v.Enum()) == nil
}

// unknownIn reports whether m, at path, or a message in it holds an unknown field or an undeclared enum number, and the path of the message that holds it: the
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
		if !m.Has(fd) {
			continue
		}
		if undeclaredEnum(fd, m.Get(fd)) {
			return path, true
		}
		if fd.Message() == nil {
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
