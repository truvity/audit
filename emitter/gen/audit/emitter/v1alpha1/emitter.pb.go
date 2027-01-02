// The contract of audit's emitter as a block (record 0040; docs/reference/emitter-block.md): the calls of the Go emitter
// (github.com/truvity/audit/emitter) as a Connect service, so that a process that is not in Go reaches the emitter through a Go
// process that serves it on a UNIX socket. Each call is the Go call of the same name, with the same checks, the same refusals and the
// same transport behind it. The messages mirror the Go values field for field and add no meaning.
//
// Who is calling. The caller is the one the socket's guard admitted (atoom's socket guard, by the peer's uid), or the one that the
// serving process otherwise knows. A serving process may serve many callers, each with an emitter of its own component (record 0052):
// it then holds each caller to its component. No request carries an
// identity, a token or the name of a product: the product, the scope and the component of every record are the configuration of the
// process that serves the contract, and the action table is the one that process loaded. The release is that configuration's too,
// unless an event names its own (Event.release) or the process is configured to have none.
//
// How a call refuses. A refusal is a Connect error that carries the atoom.common.v1alpha1.Refusal detail: a reason from the closed list
// below and the path of the request field at fault, never a value. The codes and reasons are the emitter's own and are not changed on
// the way out.
//
//   invalid_argument      schema       a field of the event is missing, malformed or not allowed for the action, or the record does not validate
//                                       against the schema of its action; the path names the member. A release that is not a semantic version,
//                                       or none where the serving process has none of its own, is refused so (path release)
//   invalid_argument      bound        a string, an object, a list or a number is longer, deeper or larger than the bound
//   invalid_argument      meter        a use names a meter that the action's row does not declare, or one that is retired
//   invalid_argument      envelope     the payload of SendMessage is not a record or the versioned envelope of a record and its usage events
//   invalid_argument      unknown_field  the request holds, at any depth, a field, or a word or number of an enum, that the serving process
//                                       does not know; the path names the nearest declared parent (empty at the top), with "*" for what is
//                                       in a map's value, and never the unknown name or number. Nothing is sent or counted
//   failed_precondition   message_id   the message id is not a UUIDv7 in the canonical form, or is too far from the clock, or does not match the payload; or,
//                                       where the serving process requires one, a call with a usage part has none (path message_id)
//   failed_precondition   occurred_at  the time of the action comes without a message id (path message_id), or is more than 13 days behind the
//                                       clock (path occurred_at.past) or more than 2 minutes ahead of it (path occurred_at.future)
//   failed_precondition   too_old      the id of the message that SendMessage is given is more than 13 days behind the clock (path
//                                       message_id.time)
//   failed_precondition   original_id  original_id is not a UUIDv7 in the canonical form (path original_id), or is not older than the
//                                       message id (path original_id.time)
//   failed_precondition   call         a best-effort call carries a usage part (path usage), or BuildMessage carries caller_lost (path
//                                       caller_lost)
//   failed_precondition   keys         the event names a subject by its value, and the process serving the contract has no pseudonym
//                                       key host; audit-receiver (record 0052; planned) also when its key host will not make the
//                                       pseudonym, for a cause that is neither rule nor erased
//   unavailable           importing    the seal host of the pseudonym key has an unfinished import of wrapped keys into its store, and makes
//                                       no pseudonym until it is ended; nothing is wrong with the event
//   internal              schema       the host of the pseudonym key answered with a MAC that is too short
//   permission_denied     rule         the host's rules refused the call; or, with many callers, the action's row names another component
//                                       than the caller's (path action), or the payload of SendMessage is of another component, product or
//                                       scope (the path names the member of the record, or usage.source)
//   permission_denied     erased       audit-receiver only (record 0052; planned): the tenant's pseudonym key is erased (record 0048),
//                                       so the event can never be recorded with that subject (path subject)
//   unauthenticated       token        audit-receiver only (record 0052; planned): the caller's token is not valid
//   permission_denied     caller       a serving process of many callers has no emitter for this one: the caller is not listed
//   canceled              canceled     the caller went away
//   deadline_exceeded     deadline     the caller's deadline passed
//   (the code of the cause) upstream     the transport or the pseudonym key host failed with a Connect error that gave no reason
//   internal              internal     a fault of the emitter's host that is not a Connect error; the message holds nothing else
//
// What a product with stored rows does after a refusal (the row is wrong, this row waits, all rows wait, there was no answer) is
// one line for each reason in emitter/vectors/refusal-kind-vectors.json (record 0052). A new reason is not added without its line.
// After an answer of the kind no_answer the caller does not know whether the record is stored. What it does then is in
// docs/reference/emitters.md, "When a call ends without an answer".
//
// A failure of the transport behind the emitter (the port the emitter hands the message to), or of the host of the pseudonym key, keeps
// the code that it gave, unavailable among them, and keeps its detail when it has one; when it has none the reason is upstream, and
// nothing of its text (a path, an address) reaches the caller. The caller decides what that means for its operation, as it does for the
// Go calls: the emitter keeps no queue and does not retry.

// Code generated by protoc-gen-go. DO NOT EDIT.
// versions:
// 	protoc-gen-go v1.36.12
// 	protoc        (unknown)
// source: audit/emitter/v1alpha1/emitter.proto

package emitterv1alpha1

import (
	protoreflect "google.golang.org/protobuf/reflect/protoreflect"
	protoimpl "google.golang.org/protobuf/runtime/protoimpl"
	timestamppb "google.golang.org/protobuf/types/known/timestamppb"
	reflect "reflect"
	sync "sync"
	unsafe "unsafe"
)

const (
	// Verify that this generated code is sufficiently up-to-date.
	_ = protoimpl.EnforceVersion(20 - protoimpl.MinVersion)
	// Verify that runtime/protoimpl is sufficiently up-to-date.
	_ = protoimpl.EnforceVersion(protoimpl.MaxVersion - 20)
)

// Status is OCSF's status_id of the outcome of an action. Any value but the two named is refused (reason schema, field status).
type Status int32

const (
	Status_STATUS_UNSPECIFIED Status = 0 // not set; refused
	Status_STATUS_SUCCESS     Status = 1 // the action succeeded
	Status_STATUS_FAILURE     Status = 2 // the action failed, a refusal included
)

// Enum value maps for Status.
var (
	Status_name = map[int32]string{
		0: "STATUS_UNSPECIFIED",
		1: "STATUS_SUCCESS",
		2: "STATUS_FAILURE",
	}
	Status_value = map[string]int32{
		"STATUS_UNSPECIFIED": 0,
		"STATUS_SUCCESS":     1,
		"STATUS_FAILURE":     2,
	}
)

func (x Status) Enum() *Status {
	p := new(Status)
	*p = x
	return p
}

func (x Status) String() string {
	return protoimpl.X.EnumStringOf(x.Descriptor(), protoreflect.EnumNumber(x))
}

func (Status) Descriptor() protoreflect.EnumDescriptor {
	return file_audit_emitter_v1alpha1_emitter_proto_enumTypes[0].Descriptor()
}

func (Status) Type() protoreflect.EnumType {
	return &file_audit_emitter_v1alpha1_emitter_proto_enumTypes[0]
}

func (x Status) Number() protoreflect.EnumNumber {
	return protoreflect.EnumNumber(x)
}

// Deprecated: Use Status.Descriptor instead.
func (Status) EnumDescriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{0}
}

// Decision is the outcome of a policy decision: OCSF's security_control action_id.
type Decision int32

const (
	Decision_DECISION_UNSPECIFIED Decision = 0 // none is recorded
	Decision_DECISION_ALLOWED     Decision = 1 // action_id 1
	Decision_DECISION_DENIED      Decision = 2 // action_id 2
)

// Enum value maps for Decision.
var (
	Decision_name = map[int32]string{
		0: "DECISION_UNSPECIFIED",
		1: "DECISION_ALLOWED",
		2: "DECISION_DENIED",
	}
	Decision_value = map[string]int32{
		"DECISION_UNSPECIFIED": 0,
		"DECISION_ALLOWED":     1,
		"DECISION_DENIED":      2,
	}
)

func (x Decision) Enum() *Decision {
	p := new(Decision)
	*p = x
	return p
}

func (x Decision) String() string {
	return protoimpl.X.EnumStringOf(x.Descriptor(), protoreflect.EnumNumber(x))
}

func (Decision) Descriptor() protoreflect.EnumDescriptor {
	return file_audit_emitter_v1alpha1_emitter_proto_enumTypes[1].Descriptor()
}

func (Decision) Type() protoreflect.EnumType {
	return &file_audit_emitter_v1alpha1_emitter_proto_enumTypes[1]
}

func (x Decision) Number() protoreflect.EnumNumber {
	return protoreflect.EnumNumber(x)
}

// Deprecated: Use Decision.Descriptor instead.
func (Decision) EnumDescriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{1}
}

// Action is the action of an event, as a row of the product's action table names it. It is emitter.Action.
type Action struct {
	state         protoimpl.MessageState `protogen:"open.v1"`
	Name          string                 `protobuf:"bytes,1,opt,name=name,proto3" json:"name,omitempty"`                                     // metadata.event_code, e.g. "key.sign"
	ClassUid      int32                  `protobuf:"varint,2,opt,name=class_uid,json=classUid,proto3" json:"class_uid,omitempty"`            // the OCSF class, e.g. 6003
	ActivityId    int32                  `protobuf:"varint,3,opt,name=activity_id,json=activityId,proto3" json:"activity_id,omitempty"`      // the OCSF activity within the class, e.g. 99
	ActivityName  string                 `protobuf:"bytes,4,opt,name=activity_name,json=activityName,proto3" json:"activity_name,omitempty"` // activity_name; required when activity_id is 99
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *Action) Reset() {
	*x = Action{}
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[0]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *Action) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*Action) ProtoMessage() {}

func (x *Action) ProtoReflect() protoreflect.Message {
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[0]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use Action.ProtoReflect.Descriptor instead.
func (*Action) Descriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{0}
}

func (x *Action) GetName() string {
	if x != nil {
		return x.Name
	}
	return ""
}

func (x *Action) GetClassUid() int32 {
	if x != nil {
		return x.ClassUid
	}
	return 0
}

func (x *Action) GetActivityId() int32 {
	if x != nil {
		return x.ActivityId
	}
	return 0
}

func (x *Action) GetActivityName() string {
	if x != nil {
		return x.ActivityName
	}
	return ""
}

// Subject is the person or external actor an event concerns. It is emitter.Subject. It carries either value, the plain identifier,
// or pseudonym, a pseudonym that the caller made itself: never both and never none (reason schema, path subject). The emitter turns
// a value into a pseudonym with the pseudonym key host of the process that serves the contract and never sends it.
type Subject struct {
	state  protoimpl.MessageState `protogen:"open.v1"`
	Tenant string                 `protobuf:"bytes,1,opt,name=tenant,proto3" json:"tenant,omitempty"` // the tenant whose pseudonym key is used
	Kind   string                 `protobuf:"bytes,2,opt,name=kind,proto3" json:"kind,omitempty"`     // the kind of identity, e.g. "person"; required
	Value  string                 `protobuf:"bytes,3,opt,name=value,proto3" json:"value,omitempty"`   // the stable identifier of that kind; empty when pseudonym is set
	// A ready pseudonym in place of value (record 0054), for a product that holds a pseudonym key of its own: p1.<YYYYMM>.<22
	// characters of base64url>, the first 128 bits of the keyed hash (PseudonymInput and FormatPseudonym in Go, pseudonym_input and
	// format_pseudonym in Rust). The month, in UTC, is that of the record's time (occurred_at when set), with two minutes of tolerance
	// at the edge of a month on both sides; with original_id set it may also be that of the old id's time. A wrong form or month is
	// refused (reason schema, path subject.pseudonym). It is written into the record as it is: no key host is asked, and a serving
	// process without one serves it. A serving process older than this field refuses the request as unknown_field.
	Pseudonym     string `protobuf:"bytes,4,opt,name=pseudonym,proto3" json:"pseudonym,omitempty"`
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *Subject) Reset() {
	*x = Subject{}
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[1]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *Subject) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*Subject) ProtoMessage() {}

func (x *Subject) ProtoReflect() protoreflect.Message {
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[1]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use Subject.ProtoReflect.Descriptor instead.
func (*Subject) Descriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{1}
}

func (x *Subject) GetTenant() string {
	if x != nil {
		return x.Tenant
	}
	return ""
}

func (x *Subject) GetKind() string {
	if x != nil {
		return x.Kind
	}
	return ""
}

func (x *Subject) GetValue() string {
	if x != nil {
		return x.Value
	}
	return ""
}

func (x *Subject) GetPseudonym() string {
	if x != nil {
		return x.Pseudonym
	}
	return ""
}

// PolicyRef is the decision that gated an action. It is emitter.PolicyRef.
type PolicyRef struct {
	state         protoimpl.MessageState `protogen:"open.v1"`
	DecisionId    string                 `protobuf:"bytes,1,opt,name=decision_id,json=decisionId,proto3" json:"decision_id,omitempty"`                 // policy.uid; required
	Digest        string                 `protobuf:"bytes,2,opt,name=digest,proto3" json:"digest,omitempty"`                                           // policy.version
	PolicyIds     []string               `protobuf:"bytes,3,rep,name=policy_ids,json=policyIds,proto3" json:"policy_ids,omitempty"`                    // authorizations[].policy.uid, one per policy that took part
	Decision      Decision               `protobuf:"varint,4,opt,name=decision,proto3,enum=audit.emitter.v1alpha1.Decision" json:"decision,omitempty"` // action_id and authorizations[].decision; unspecified records none
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *PolicyRef) Reset() {
	*x = PolicyRef{}
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[2]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *PolicyRef) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*PolicyRef) ProtoMessage() {}

func (x *PolicyRef) ProtoReflect() protoreflect.Message {
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[2]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use PolicyRef.ProtoReflect.Descriptor instead.
func (*PolicyRef) Descriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{2}
}

func (x *PolicyRef) GetDecisionId() string {
	if x != nil {
		return x.DecisionId
	}
	return ""
}

func (x *PolicyRef) GetDigest() string {
	if x != nil {
		return x.Digest
	}
	return ""
}

func (x *PolicyRef) GetPolicyIds() []string {
	if x != nil {
		return x.PolicyIds
	}
	return nil
}

func (x *PolicyRef) GetDecision() Decision {
	if x != nil {
		return x.Decision
	}
	return Decision_DECISION_UNSPECIFIED
}

// Entity is the thing an Entity Management action changed. It is emitter.Entity.
type Entity struct {
	state         protoimpl.MessageState `protogen:"open.v1"`
	Type          string                 `protobuf:"bytes,1,opt,name=type,proto3" json:"type,omitempty"` // a closed word that names the kind of thing; required
	Name          string                 `protobuf:"bytes,2,opt,name=name,proto3" json:"name,omitempty"` // at least one of name and uid is required
	Uid           string                 `protobuf:"bytes,3,opt,name=uid,proto3" json:"uid,omitempty"`
	Version       string                 `protobuf:"bytes,4,opt,name=version,proto3" json:"version,omitempty"` // a decimal number
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *Entity) Reset() {
	*x = Entity{}
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[3]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *Entity) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*Entity) ProtoMessage() {}

func (x *Entity) ProtoReflect() protoreflect.Message {
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[3]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use Entity.ProtoReflect.Descriptor instead.
func (*Entity) Descriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{3}
}

func (x *Entity) GetType() string {
	if x != nil {
		return x.Type
	}
	return ""
}

func (x *Entity) GetName() string {
	if x != nil {
		return x.Name
	}
	return ""
}

func (x *Entity) GetUid() string {
	if x != nil {
		return x.Uid
	}
	return ""
}

func (x *Entity) GetVersion() string {
	if x != nil {
		return x.Version
	}
	return ""
}

// StringList is a list of strings, a value of the product object.
type StringList struct {
	state         protoimpl.MessageState `protogen:"open.v1"`
	Values        []string               `protobuf:"bytes,1,rep,name=values,proto3" json:"values,omitempty"`
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *StringList) Reset() {
	*x = StringList{}
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[4]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *StringList) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*StringList) ProtoMessage() {}

func (x *StringList) ProtoReflect() protoreflect.Message {
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[4]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use StringList.ProtoReflect.Descriptor instead.
func (*StringList) Descriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{4}
}

func (x *StringList) GetValues() []string {
	if x != nil {
		return x.Values
	}
	return nil
}

// ProductValue is one value of the product object: the types of emitter.Event.ProductObject and no others (string, bool, int64 with
// |v| <= 2^53-1, a list of strings, a nested object). A value with none of them set is refused (reason schema, with the path of the member).
type ProductValue struct {
	state protoimpl.MessageState `protogen:"open.v1"`
	// Types that are valid to be assigned to Kind:
	//
	//	*ProductValue_StringValue
	//	*ProductValue_BoolValue
	//	*ProductValue_IntValue
	//	*ProductValue_StringList
	//	*ProductValue_Object
	Kind          isProductValue_Kind `protobuf_oneof:"kind"`
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *ProductValue) Reset() {
	*x = ProductValue{}
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[5]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *ProductValue) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*ProductValue) ProtoMessage() {}

func (x *ProductValue) ProtoReflect() protoreflect.Message {
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[5]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use ProductValue.ProtoReflect.Descriptor instead.
func (*ProductValue) Descriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{5}
}

func (x *ProductValue) GetKind() isProductValue_Kind {
	if x != nil {
		return x.Kind
	}
	return nil
}

func (x *ProductValue) GetStringValue() string {
	if x != nil {
		if x, ok := x.Kind.(*ProductValue_StringValue); ok {
			return x.StringValue
		}
	}
	return ""
}

func (x *ProductValue) GetBoolValue() bool {
	if x != nil {
		if x, ok := x.Kind.(*ProductValue_BoolValue); ok {
			return x.BoolValue
		}
	}
	return false
}

func (x *ProductValue) GetIntValue() int64 {
	if x != nil {
		if x, ok := x.Kind.(*ProductValue_IntValue); ok {
			return x.IntValue
		}
	}
	return 0
}

func (x *ProductValue) GetStringList() *StringList {
	if x != nil {
		if x, ok := x.Kind.(*ProductValue_StringList); ok {
			return x.StringList
		}
	}
	return nil
}

func (x *ProductValue) GetObject() *ProductObject {
	if x != nil {
		if x, ok := x.Kind.(*ProductValue_Object); ok {
			return x.Object
		}
	}
	return nil
}

type isProductValue_Kind interface {
	isProductValue_Kind()
}

type ProductValue_StringValue struct {
	StringValue string `protobuf:"bytes,1,opt,name=string_value,json=stringValue,proto3,oneof"`
}

type ProductValue_BoolValue struct {
	BoolValue bool `protobuf:"varint,2,opt,name=bool_value,json=boolValue,proto3,oneof"`
}

type ProductValue_IntValue struct {
	IntValue int64 `protobuf:"varint,3,opt,name=int_value,json=intValue,proto3,oneof"`
}

type ProductValue_StringList struct {
	StringList *StringList `protobuf:"bytes,4,opt,name=string_list,json=stringList,proto3,oneof"`
}

type ProductValue_Object struct {
	Object *ProductObject `protobuf:"bytes,5,opt,name=object,proto3,oneof"`
}

func (*ProductValue_StringValue) isProductValue_Kind() {}

func (*ProductValue_BoolValue) isProductValue_Kind() {}

func (*ProductValue_IntValue) isProductValue_Kind() {}

func (*ProductValue_StringList) isProductValue_Kind() {}

func (*ProductValue_Object) isProductValue_Kind() {}

// ProductObject is the product object, unmapped.<product>, or an object nested in it. The members "lost", "caller_lost" and
// "original_id" at the top are the emitter's own and are refused when a caller sends them.
type ProductObject struct {
	state         protoimpl.MessageState   `protogen:"open.v1"`
	Members       map[string]*ProductValue `protobuf:"bytes,1,rep,name=members,proto3" json:"members,omitempty" protobuf_key:"bytes,1,opt,name=key" protobuf_val:"bytes,2,opt,name=value"`
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *ProductObject) Reset() {
	*x = ProductObject{}
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[6]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *ProductObject) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*ProductObject) ProtoMessage() {}

func (x *ProductObject) ProtoReflect() protoreflect.Message {
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[6]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use ProductObject.ProtoReflect.Descriptor instead.
func (*ProductObject) Descriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{6}
}

func (x *ProductObject) GetMembers() map[string]*ProductValue {
	if x != nil {
		return x.Members
	}
	return nil
}

// Use is one measurement of a usage part. It is emitter.Use.
type Use struct {
	state         protoimpl.MessageState `protogen:"open.v1"`
	Meter         string                 `protobuf:"bytes,1,opt,name=meter,proto3" json:"meter,omitempty"`    // a meter of the action's row
	Amount        int64                  `protobuf:"varint,2,opt,name=amount,proto3" json:"amount,omitempty"` // signed, within +-(2^53-1)
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *Use) Reset() {
	*x = Use{}
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[7]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *Use) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*Use) ProtoMessage() {}

func (x *Use) ProtoReflect() protoreflect.Message {
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[7]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use Use.ProtoReflect.Descriptor instead.
func (*Use) Descriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{7}
}

func (x *Use) GetMeter() string {
	if x != nil {
		return x.Meter
	}
	return ""
}

func (x *Use) GetAmount() int64 {
	if x != nil {
		return x.Amount
	}
	return 0
}

// Usage is the usage part of an event. It is emitter.Usage. Only EmitRequired, EmitBlocking and BuildMessage accept it.
type Usage struct {
	state          protoimpl.MessageState `protogen:"open.v1"`
	CustomerId     string                 `protobuf:"bytes,1,opt,name=customer_id,json=customerId,proto3" json:"customer_id,omitempty"`                   // data.customer_id; required
	ProductId      string                 `protobuf:"bytes,2,opt,name=product_id,json=productId,proto3" json:"product_id,omitempty"`                      // data.product_id; required
	OrganizationId *string                `protobuf:"bytes,3,opt,name=organization_id,json=organizationId,proto3,oneof" json:"organization_id,omitempty"` // data.organization_id; unset leaves it out, set and empty is refused
	RequestId      string                 `protobuf:"bytes,4,opt,name=request_id,json=requestId,proto3" json:"request_id,omitempty"`                      // data.request_id; empty for none
	Key            string                 `protobuf:"bytes,5,opt,name=key,proto3" json:"key,omitempty"`                                                   // the aggregation key; empty is the event's tenant
	Uses           []*Use                 `protobuf:"bytes,6,rep,name=uses,proto3" json:"uses,omitempty"`                                                 // one usage event each; at least one and at most 64
	unknownFields  protoimpl.UnknownFields
	sizeCache      protoimpl.SizeCache
}

func (x *Usage) Reset() {
	*x = Usage{}
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[8]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *Usage) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*Usage) ProtoMessage() {}

func (x *Usage) ProtoReflect() protoreflect.Message {
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[8]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use Usage.ProtoReflect.Descriptor instead.
func (*Usage) Descriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{8}
}

func (x *Usage) GetCustomerId() string {
	if x != nil {
		return x.CustomerId
	}
	return ""
}

func (x *Usage) GetProductId() string {
	if x != nil {
		return x.ProductId
	}
	return ""
}

func (x *Usage) GetOrganizationId() string {
	if x != nil && x.OrganizationId != nil {
		return *x.OrganizationId
	}
	return ""
}

func (x *Usage) GetRequestId() string {
	if x != nil {
		return x.RequestId
	}
	return ""
}

func (x *Usage) GetKey() string {
	if x != nil {
		return x.Key
	}
	return ""
}

func (x *Usage) GetUses() []*Use {
	if x != nil {
		return x.Uses
	}
	return nil
}

// CallerLost is a caller's own count of the best-effort facts of the record's tenant that it lost: before a call (for example one that it
// could not build, such as without a pseudonym of its own) or without an answer. A call that the serving process answered is that
// process's to count, in "lost". The record holds this one in unmapped.<product>.caller_lost, beside "lost" (record 0052). It is
// emitter.CallerLost.
type CallerLost struct {
	state         protoimpl.MessageState `protogen:"open.v1"`
	Process       string                 `protobuf:"bytes,1,opt,name=process,proto3" json:"process,omitempty"` // 16 lower-case hex digits, random for the life of one process of the caller; required
	Total         int64                  `protobuf:"varint,2,opt,name=total,proto3" json:"total,omitempty"`    // the running total of the process, from 1 to 2^53-1
	Since         int64                  `protobuf:"varint,3,opt,name=since,proto3" json:"since,omitempty"`    // the time of the first loss not yet reported, in Unix milliseconds, from 0 to 2^53-1
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *CallerLost) Reset() {
	*x = CallerLost{}
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[9]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *CallerLost) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*CallerLost) ProtoMessage() {}

func (x *CallerLost) ProtoReflect() protoreflect.Message {
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[9]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use CallerLost.ProtoReflect.Descriptor instead.
func (*CallerLost) Descriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{9}
}

func (x *CallerLost) GetProcess() string {
	if x != nil {
		return x.Process
	}
	return ""
}

func (x *CallerLost) GetTotal() int64 {
	if x != nil {
		return x.Total
	}
	return 0
}

func (x *CallerLost) GetSince() int64 {
	if x != nil {
		return x.Since
	}
	return 0
}

// Event is one audit event. It is emitter.Event, field for field.
type Event struct {
	state             protoimpl.MessageState `protogen:"open.v1"`
	Action            *Action                `protobuf:"bytes,1,opt,name=action,proto3" json:"action,omitempty"`
	Status            Status                 `protobuf:"varint,2,opt,name=status,proto3,enum=audit.emitter.v1alpha1.Status" json:"status,omitempty"`
	StatusCode        string                 `protobuf:"bytes,3,opt,name=status_code,json=statusCode,proto3" json:"status_code,omitempty"`                          // a closed reason, e.g. "grant"; empty on success
	Tenant            string                 `protobuf:"bytes,4,opt,name=tenant,proto3" json:"tenant,omitempty"`                                                    // metadata.tenant_uid; empty is the operator's own tenant
	Subject           *Subject               `protobuf:"bytes,5,opt,name=subject,proto3" json:"subject,omitempty"`                                                  // optional
	Policy            *PolicyRef             `protobuf:"bytes,6,opt,name=policy,proto3" json:"policy,omitempty"`                                                    // optional
	ProductObject     *ProductObject         `protobuf:"bytes,7,opt,name=product_object,json=productObject,proto3" json:"product_object,omitempty"`                 // optional
	Facts             int64                  `protobuf:"varint,8,opt,name=facts,proto3" json:"facts,omitempty"`                                                     // the number of facts the event stands for, when it is more than one; zero and one are one
	Entity            *Entity                `protobuf:"bytes,9,opt,name=entity,proto3" json:"entity,omitempty"`                                                    // required for Entity Management, refused elsewhere
	Caller            string                 `protobuf:"bytes,10,opt,name=caller,proto3" json:"caller,omitempty"`                                                   // src_endpoint.name of an API Activity action: the peer the transport named; the source of the fact, not the caller of this call
	Operation         string                 `protobuf:"bytes,11,opt,name=operation,proto3" json:"operation,omitempty"`                                             // api.operation of an API Activity action
	SubjectBestEffort bool                   `protobuf:"varint,12,opt,name=subject_best_effort,json=subjectBestEffort,proto3" json:"subject_best_effort,omitempty"` // the record is written without its subject when the pseudonym cannot be made; for a refusal only
	Usage             *Usage                 `protobuf:"bytes,13,opt,name=usage,proto3" json:"usage,omitempty"`                                                     // optional; see the calls that accept it
	// The id the caller chooses: a UUIDv7 in the canonical lower-case form; empty, the emitter makes one. A repeat of an event carries
	// the same id and never another event's (docs/reference/emitters.md, "When a call ends without an answer").
	MessageId string `protobuf:"bytes,14,opt,name=message_id,json=messageId,proto3" json:"message_id,omitempty"`
	// The time at which the action occurred, for an event that is built later than its action: the record's time, in whole milliseconds.
	// Unset, the emitter takes its clock. It is valid only with message_id, whose time is then held to it; it may be 13 days behind the
	// emitter's clock and 2 minutes ahead of it.
	OccurredAt *timestamppb.Timestamp `protobuf:"bytes,15,opt,name=occurred_at,json=occurredAt,proto3" json:"occurred_at,omitempty"`
	// Set on a repair only: the id of the message whose row was too old to be sent, or whose content a person had to correct. The
	// emitter writes it as original_id of the product object and as data.original_id of each usage event. A UUIDv7 in the
	// canonical lower-case form whose time is earlier than the message id's; empty, the event is not a repair. A serving process
	// older than this field refuses the request as unknown_field.
	OriginalId string `protobuf:"bytes,16,opt,name=original_id,json=originalId,proto3" json:"original_id,omitempty"`
	// The release of the product that did the action: metadata.product.version, a semantic version without a "v", at most 1024
	// bytes (StringMax; longer is refused with the reason bound). Empty, the release of the
	// serving process's configuration is used; a serving process that has none refuses the event (reason schema, path release).
	// SendMessage needs none: a stored message holds its release. A serving process older than this field refuses the request as
	// unknown_field. The writer does not compare it with the release of its catalogue (record 0043): it judges the action and the
	// schema. So a release with a new action or a new member needs its catalogue at the writer before it starts, and a release
	// without one needs nothing.
	Release string `protobuf:"bytes,17,opt,name=release,proto3" json:"release,omitempty"`
	// The caller's count of lost facts (record 0052). Accepted by the four emit calls and refused by BuildMessage, whose message is
	// stored and sent later (reason call, path caller_lost). A serving process older than this field refuses the request as
	// unknown_field, and a writer older than it refuses the record: update the writer first, then the serving process, then the
	// product. Going back is the reverse order: the product first, then the serving process, the writer last.
	// A repeat sends the same event again, caller_lost included, also when the count has grown since: the writer drops a repeat by
	// its id without comparing the bytes, so the first one stored counts. The grown total goes with the next event.
	// One fact can be in this count and in "lost", and may even be stored, for example when the caller's deadline passed while the
	// serving process was sending. Both totals can count a fact that is stored: a reader does not add them.
	CallerLost *CallerLost `protobuf:"bytes,18,opt,name=caller_lost,json=callerLost,proto3" json:"caller_lost,omitempty"`
	// metadata.correlation_uid: 1 to 64 of A-Z, a-z, 0-9, '_' and '-'. Set, it wins over the id of the call that is being served (the
	// context or the header), and one that is not of that form is refused (reason schema, path correlation_id). Empty, that id is
	// taken, and dropped when it is not of the form. The records of one action, such as the request and its later result, carry the same
	// id, so that a reader finds a request without a result. A serving process older than this field refuses the request as
	// unknown_field.
	CorrelationId string `protobuf:"bytes,19,opt,name=correlation_id,json=correlationId,proto3" json:"correlation_id,omitempty"`
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *Event) Reset() {
	*x = Event{}
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[10]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *Event) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*Event) ProtoMessage() {}

func (x *Event) ProtoReflect() protoreflect.Message {
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[10]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use Event.ProtoReflect.Descriptor instead.
func (*Event) Descriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{10}
}

func (x *Event) GetAction() *Action {
	if x != nil {
		return x.Action
	}
	return nil
}

func (x *Event) GetStatus() Status {
	if x != nil {
		return x.Status
	}
	return Status_STATUS_UNSPECIFIED
}

func (x *Event) GetStatusCode() string {
	if x != nil {
		return x.StatusCode
	}
	return ""
}

func (x *Event) GetTenant() string {
	if x != nil {
		return x.Tenant
	}
	return ""
}

func (x *Event) GetSubject() *Subject {
	if x != nil {
		return x.Subject
	}
	return nil
}

func (x *Event) GetPolicy() *PolicyRef {
	if x != nil {
		return x.Policy
	}
	return nil
}

func (x *Event) GetProductObject() *ProductObject {
	if x != nil {
		return x.ProductObject
	}
	return nil
}

func (x *Event) GetFacts() int64 {
	if x != nil {
		return x.Facts
	}
	return 0
}

func (x *Event) GetEntity() *Entity {
	if x != nil {
		return x.Entity
	}
	return nil
}

func (x *Event) GetCaller() string {
	if x != nil {
		return x.Caller
	}
	return ""
}

func (x *Event) GetOperation() string {
	if x != nil {
		return x.Operation
	}
	return ""
}

func (x *Event) GetSubjectBestEffort() bool {
	if x != nil {
		return x.SubjectBestEffort
	}
	return false
}

func (x *Event) GetUsage() *Usage {
	if x != nil {
		return x.Usage
	}
	return nil
}

func (x *Event) GetMessageId() string {
	if x != nil {
		return x.MessageId
	}
	return ""
}

func (x *Event) GetOccurredAt() *timestamppb.Timestamp {
	if x != nil {
		return x.OccurredAt
	}
	return nil
}

func (x *Event) GetOriginalId() string {
	if x != nil {
		return x.OriginalId
	}
	return ""
}

func (x *Event) GetRelease() string {
	if x != nil {
		return x.Release
	}
	return ""
}

func (x *Event) GetCallerLost() *CallerLost {
	if x != nil {
		return x.CallerLost
	}
	return nil
}

func (x *Event) GetCorrelationId() string {
	if x != nil {
		return x.CorrelationId
	}
	return ""
}

type EmitRequest struct {
	state         protoimpl.MessageState `protogen:"open.v1"`
	Event         *Event                 `protobuf:"bytes,1,opt,name=event,proto3" json:"event,omitempty"`
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *EmitRequest) Reset() {
	*x = EmitRequest{}
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[11]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *EmitRequest) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*EmitRequest) ProtoMessage() {}

func (x *EmitRequest) ProtoReflect() protoreflect.Message {
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[11]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use EmitRequest.ProtoReflect.Descriptor instead.
func (*EmitRequest) Descriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{11}
}

func (x *EmitRequest) GetEvent() *Event {
	if x != nil {
		return x.Event
	}
	return nil
}

type EmitResponse struct {
	state         protoimpl.MessageState `protogen:"open.v1"`
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *EmitResponse) Reset() {
	*x = EmitResponse{}
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[12]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *EmitResponse) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*EmitResponse) ProtoMessage() {}

func (x *EmitResponse) ProtoReflect() protoreflect.Message {
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[12]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use EmitResponse.ProtoReflect.Descriptor instead.
func (*EmitResponse) Descriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{12}
}

type EmitRequiredRequest struct {
	state         protoimpl.MessageState `protogen:"open.v1"`
	Event         *Event                 `protobuf:"bytes,1,opt,name=event,proto3" json:"event,omitempty"`
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *EmitRequiredRequest) Reset() {
	*x = EmitRequiredRequest{}
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[13]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *EmitRequiredRequest) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*EmitRequiredRequest) ProtoMessage() {}

func (x *EmitRequiredRequest) ProtoReflect() protoreflect.Message {
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[13]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use EmitRequiredRequest.ProtoReflect.Descriptor instead.
func (*EmitRequiredRequest) Descriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{13}
}

func (x *EmitRequiredRequest) GetEvent() *Event {
	if x != nil {
		return x.Event
	}
	return nil
}

type EmitRequiredResponse struct {
	state         protoimpl.MessageState `protogen:"open.v1"`
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *EmitRequiredResponse) Reset() {
	*x = EmitRequiredResponse{}
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[14]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *EmitRequiredResponse) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*EmitRequiredResponse) ProtoMessage() {}

func (x *EmitRequiredResponse) ProtoReflect() protoreflect.Message {
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[14]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use EmitRequiredResponse.ProtoReflect.Descriptor instead.
func (*EmitRequiredResponse) Descriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{14}
}

type EmitBlockingRequest struct {
	state         protoimpl.MessageState `protogen:"open.v1"`
	Event         *Event                 `protobuf:"bytes,1,opt,name=event,proto3" json:"event,omitempty"`
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *EmitBlockingRequest) Reset() {
	*x = EmitBlockingRequest{}
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[15]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *EmitBlockingRequest) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*EmitBlockingRequest) ProtoMessage() {}

func (x *EmitBlockingRequest) ProtoReflect() protoreflect.Message {
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[15]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use EmitBlockingRequest.ProtoReflect.Descriptor instead.
func (*EmitBlockingRequest) Descriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{15}
}

func (x *EmitBlockingRequest) GetEvent() *Event {
	if x != nil {
		return x.Event
	}
	return nil
}

type EmitBlockingResponse struct {
	state         protoimpl.MessageState `protogen:"open.v1"`
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *EmitBlockingResponse) Reset() {
	*x = EmitBlockingResponse{}
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[16]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *EmitBlockingResponse) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*EmitBlockingResponse) ProtoMessage() {}

func (x *EmitBlockingResponse) ProtoReflect() protoreflect.Message {
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[16]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use EmitBlockingResponse.ProtoReflect.Descriptor instead.
func (*EmitBlockingResponse) Descriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{16}
}

type EmitBlockingBestEffortRequest struct {
	state         protoimpl.MessageState `protogen:"open.v1"`
	Event         *Event                 `protobuf:"bytes,1,opt,name=event,proto3" json:"event,omitempty"`
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *EmitBlockingBestEffortRequest) Reset() {
	*x = EmitBlockingBestEffortRequest{}
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[17]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *EmitBlockingBestEffortRequest) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*EmitBlockingBestEffortRequest) ProtoMessage() {}

func (x *EmitBlockingBestEffortRequest) ProtoReflect() protoreflect.Message {
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[17]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use EmitBlockingBestEffortRequest.ProtoReflect.Descriptor instead.
func (*EmitBlockingBestEffortRequest) Descriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{17}
}

func (x *EmitBlockingBestEffortRequest) GetEvent() *Event {
	if x != nil {
		return x.Event
	}
	return nil
}

type EmitBlockingBestEffortResponse struct {
	state         protoimpl.MessageState `protogen:"open.v1"`
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *EmitBlockingBestEffortResponse) Reset() {
	*x = EmitBlockingBestEffortResponse{}
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[18]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *EmitBlockingBestEffortResponse) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*EmitBlockingBestEffortResponse) ProtoMessage() {}

func (x *EmitBlockingBestEffortResponse) ProtoReflect() protoreflect.Message {
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[18]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use EmitBlockingBestEffortResponse.ProtoReflect.Descriptor instead.
func (*EmitBlockingBestEffortResponse) Descriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{18}
}

type BuildMessageRequest struct {
	state         protoimpl.MessageState `protogen:"open.v1"`
	Event         *Event                 `protobuf:"bytes,1,opt,name=event,proto3" json:"event,omitempty"`
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *BuildMessageRequest) Reset() {
	*x = BuildMessageRequest{}
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[19]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *BuildMessageRequest) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*BuildMessageRequest) ProtoMessage() {}

func (x *BuildMessageRequest) ProtoReflect() protoreflect.Message {
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[19]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use BuildMessageRequest.ProtoReflect.Descriptor instead.
func (*BuildMessageRequest) Descriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{19}
}

func (x *BuildMessageRequest) GetEvent() *Event {
	if x != nil {
		return x.Event
	}
	return nil
}

type BuildMessageResponse struct {
	state         protoimpl.MessageState `protogen:"open.v1"`
	MessageId     string                 `protobuf:"bytes,1,opt,name=message_id,json=messageId,proto3" json:"message_id,omitempty"` // the message id: metadata.uid of the record
	Payload       []byte                 `protobuf:"bytes,2,opt,name=payload,proto3" json:"payload,omitempty"`                      // the bare record, or the versioned envelope of the record and its usage events
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *BuildMessageResponse) Reset() {
	*x = BuildMessageResponse{}
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[20]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *BuildMessageResponse) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*BuildMessageResponse) ProtoMessage() {}

func (x *BuildMessageResponse) ProtoReflect() protoreflect.Message {
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[20]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use BuildMessageResponse.ProtoReflect.Descriptor instead.
func (*BuildMessageResponse) Descriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{20}
}

func (x *BuildMessageResponse) GetMessageId() string {
	if x != nil {
		return x.MessageId
	}
	return ""
}

func (x *BuildMessageResponse) GetPayload() []byte {
	if x != nil {
		return x.Payload
	}
	return nil
}

type SendMessageRequest struct {
	state         protoimpl.MessageState `protogen:"open.v1"`
	Id            string                 `protobuf:"bytes,1,opt,name=id,proto3" json:"id,omitempty"`           // the message id, a UUIDv7 in the canonical form; it must be the record's metadata.uid
	Payload       []byte                 `protobuf:"bytes,2,opt,name=payload,proto3" json:"payload,omitempty"` // as BuildMessage returned it
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *SendMessageRequest) Reset() {
	*x = SendMessageRequest{}
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[21]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *SendMessageRequest) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*SendMessageRequest) ProtoMessage() {}

func (x *SendMessageRequest) ProtoReflect() protoreflect.Message {
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[21]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use SendMessageRequest.ProtoReflect.Descriptor instead.
func (*SendMessageRequest) Descriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{21}
}

func (x *SendMessageRequest) GetId() string {
	if x != nil {
		return x.Id
	}
	return ""
}

func (x *SendMessageRequest) GetPayload() []byte {
	if x != nil {
		return x.Payload
	}
	return nil
}

type SendMessageResponse struct {
	state         protoimpl.MessageState `protogen:"open.v1"`
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *SendMessageResponse) Reset() {
	*x = SendMessageResponse{}
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[22]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *SendMessageResponse) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*SendMessageResponse) ProtoMessage() {}

func (x *SendMessageResponse) ProtoReflect() protoreflect.Message {
	mi := &file_audit_emitter_v1alpha1_emitter_proto_msgTypes[22]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use SendMessageResponse.ProtoReflect.Descriptor instead.
func (*SendMessageResponse) Descriptor() ([]byte, []int) {
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP(), []int{22}
}

var File_audit_emitter_v1alpha1_emitter_proto protoreflect.FileDescriptor

const file_audit_emitter_v1alpha1_emitter_proto_rawDesc = "" +
	"\n" +
	"$audit/emitter/v1alpha1/emitter.proto\x12\x16audit.emitter.v1alpha1\x1a\x1fgoogle/protobuf/timestamp.proto\"\x7f\n" +
	"\x06Action\x12\x12\n" +
	"\x04name\x18\x01 \x01(\tR\x04name\x12\x1b\n" +
	"\tclass_uid\x18\x02 \x01(\x05R\bclassUid\x12\x1f\n" +
	"\vactivity_id\x18\x03 \x01(\x05R\n" +
	"activityId\x12#\n" +
	"\ractivity_name\x18\x04 \x01(\tR\factivityName\"i\n" +
	"\aSubject\x12\x16\n" +
	"\x06tenant\x18\x01 \x01(\tR\x06tenant\x12\x12\n" +
	"\x04kind\x18\x02 \x01(\tR\x04kind\x12\x14\n" +
	"\x05value\x18\x03 \x01(\tR\x05value\x12\x1c\n" +
	"\tpseudonym\x18\x04 \x01(\tR\tpseudonym\"\xa1\x01\n" +
	"\tPolicyRef\x12\x1f\n" +
	"\vdecision_id\x18\x01 \x01(\tR\n" +
	"decisionId\x12\x16\n" +
	"\x06digest\x18\x02 \x01(\tR\x06digest\x12\x1d\n" +
	"\n" +
	"policy_ids\x18\x03 \x03(\tR\tpolicyIds\x12<\n" +
	"\bdecision\x18\x04 \x01(\x0e2 .audit.emitter.v1alpha1.DecisionR\bdecision\"\\\n" +
	"\x06Entity\x12\x12\n" +
	"\x04type\x18\x01 \x01(\tR\x04type\x12\x12\n" +
	"\x04name\x18\x02 \x01(\tR\x04name\x12\x10\n" +
	"\x03uid\x18\x03 \x01(\tR\x03uid\x12\x18\n" +
	"\aversion\x18\x04 \x01(\tR\aversion\"$\n" +
	"\n" +
	"StringList\x12\x16\n" +
	"\x06values\x18\x01 \x03(\tR\x06values\"\x83\x02\n" +
	"\fProductValue\x12#\n" +
	"\fstring_value\x18\x01 \x01(\tH\x00R\vstringValue\x12\x1f\n" +
	"\n" +
	"bool_value\x18\x02 \x01(\bH\x00R\tboolValue\x12\x1d\n" +
	"\tint_value\x18\x03 \x01(\x03H\x00R\bintValue\x12E\n" +
	"\vstring_list\x18\x04 \x01(\v2\".audit.emitter.v1alpha1.StringListH\x00R\n" +
	"stringList\x12?\n" +
	"\x06object\x18\x05 \x01(\v2%.audit.emitter.v1alpha1.ProductObjectH\x00R\x06objectB\x06\n" +
	"\x04kind\"\xbf\x01\n" +
	"\rProductObject\x12L\n" +
	"\amembers\x18\x01 \x03(\v22.audit.emitter.v1alpha1.ProductObject.MembersEntryR\amembers\x1a`\n" +
	"\fMembersEntry\x12\x10\n" +
	"\x03key\x18\x01 \x01(\tR\x03key\x12:\n" +
	"\x05value\x18\x02 \x01(\v2$.audit.emitter.v1alpha1.ProductValueR\x05value:\x028\x01\"3\n" +
	"\x03Use\x12\x14\n" +
	"\x05meter\x18\x01 \x01(\tR\x05meter\x12\x16\n" +
	"\x06amount\x18\x02 \x01(\x03R\x06amount\"\xeb\x01\n" +
	"\x05Usage\x12\x1f\n" +
	"\vcustomer_id\x18\x01 \x01(\tR\n" +
	"customerId\x12\x1d\n" +
	"\n" +
	"product_id\x18\x02 \x01(\tR\tproductId\x12,\n" +
	"\x0forganization_id\x18\x03 \x01(\tH\x00R\x0eorganizationId\x88\x01\x01\x12\x1d\n" +
	"\n" +
	"request_id\x18\x04 \x01(\tR\trequestId\x12\x10\n" +
	"\x03key\x18\x05 \x01(\tR\x03key\x12/\n" +
	"\x04uses\x18\x06 \x03(\v2\x1b.audit.emitter.v1alpha1.UseR\x04usesB\x12\n" +
	"\x10_organization_id\"R\n" +
	"\n" +
	"CallerLost\x12\x18\n" +
	"\aprocess\x18\x01 \x01(\tR\aprocess\x12\x14\n" +
	"\x05total\x18\x02 \x01(\x03R\x05total\x12\x14\n" +
	"\x05since\x18\x03 \x01(\x03R\x05since\"\xe0\x06\n" +
	"\x05Event\x126\n" +
	"\x06action\x18\x01 \x01(\v2\x1e.audit.emitter.v1alpha1.ActionR\x06action\x126\n" +
	"\x06status\x18\x02 \x01(\x0e2\x1e.audit.emitter.v1alpha1.StatusR\x06status\x12\x1f\n" +
	"\vstatus_code\x18\x03 \x01(\tR\n" +
	"statusCode\x12\x16\n" +
	"\x06tenant\x18\x04 \x01(\tR\x06tenant\x129\n" +
	"\asubject\x18\x05 \x01(\v2\x1f.audit.emitter.v1alpha1.SubjectR\asubject\x129\n" +
	"\x06policy\x18\x06 \x01(\v2!.audit.emitter.v1alpha1.PolicyRefR\x06policy\x12L\n" +
	"\x0eproduct_object\x18\a \x01(\v2%.audit.emitter.v1alpha1.ProductObjectR\rproductObject\x12\x14\n" +
	"\x05facts\x18\b \x01(\x03R\x05facts\x126\n" +
	"\x06entity\x18\t \x01(\v2\x1e.audit.emitter.v1alpha1.EntityR\x06entity\x12\x16\n" +
	"\x06caller\x18\n" +
	" \x01(\tR\x06caller\x12\x1c\n" +
	"\toperation\x18\v \x01(\tR\toperation\x12.\n" +
	"\x13subject_best_effort\x18\f \x01(\bR\x11subjectBestEffort\x123\n" +
	"\x05usage\x18\r \x01(\v2\x1d.audit.emitter.v1alpha1.UsageR\x05usage\x12\x1d\n" +
	"\n" +
	"message_id\x18\x0e \x01(\tR\tmessageId\x12;\n" +
	"\voccurred_at\x18\x0f \x01(\v2\x1a.google.protobuf.TimestampR\n" +
	"occurredAt\x12\x1f\n" +
	"\voriginal_id\x18\x10 \x01(\tR\n" +
	"originalId\x12\x18\n" +
	"\arelease\x18\x11 \x01(\tR\arelease\x12C\n" +
	"\vcaller_lost\x18\x12 \x01(\v2\".audit.emitter.v1alpha1.CallerLostR\n" +
	"callerLost\x12%\n" +
	"\x0ecorrelation_id\x18\x13 \x01(\tR\rcorrelationId\"B\n" +
	"\vEmitRequest\x123\n" +
	"\x05event\x18\x01 \x01(\v2\x1d.audit.emitter.v1alpha1.EventR\x05event\"\x0e\n" +
	"\fEmitResponse\"J\n" +
	"\x13EmitRequiredRequest\x123\n" +
	"\x05event\x18\x01 \x01(\v2\x1d.audit.emitter.v1alpha1.EventR\x05event\"\x16\n" +
	"\x14EmitRequiredResponse\"J\n" +
	"\x13EmitBlockingRequest\x123\n" +
	"\x05event\x18\x01 \x01(\v2\x1d.audit.emitter.v1alpha1.EventR\x05event\"\x16\n" +
	"\x14EmitBlockingResponse\"T\n" +
	"\x1dEmitBlockingBestEffortRequest\x123\n" +
	"\x05event\x18\x01 \x01(\v2\x1d.audit.emitter.v1alpha1.EventR\x05event\" \n" +
	"\x1eEmitBlockingBestEffortResponse\"J\n" +
	"\x13BuildMessageRequest\x123\n" +
	"\x05event\x18\x01 \x01(\v2\x1d.audit.emitter.v1alpha1.EventR\x05event\"O\n" +
	"\x14BuildMessageResponse\x12\x1d\n" +
	"\n" +
	"message_id\x18\x01 \x01(\tR\tmessageId\x12\x18\n" +
	"\apayload\x18\x02 \x01(\fR\apayload\">\n" +
	"\x12SendMessageRequest\x12\x0e\n" +
	"\x02id\x18\x01 \x01(\tR\x02id\x12\x18\n" +
	"\apayload\x18\x02 \x01(\fR\apayload\"\x15\n" +
	"\x13SendMessageResponse*H\n" +
	"\x06Status\x12\x16\n" +
	"\x12STATUS_UNSPECIFIED\x10\x00\x12\x12\n" +
	"\x0eSTATUS_SUCCESS\x10\x01\x12\x12\n" +
	"\x0eSTATUS_FAILURE\x10\x02*O\n" +
	"\bDecision\x12\x18\n" +
	"\x14DECISION_UNSPECIFIED\x10\x00\x12\x14\n" +
	"\x10DECISION_ALLOWED\x10\x01\x12\x13\n" +
	"\x0fDECISION_DENIED\x10\x022\x96\x05\n" +
	"\x0eEmitterService\x12Q\n" +
	"\x04Emit\x12#.audit.emitter.v1alpha1.EmitRequest\x1a$.audit.emitter.v1alpha1.EmitResponse\x12i\n" +
	"\fEmitRequired\x12+.audit.emitter.v1alpha1.EmitRequiredRequest\x1a,.audit.emitter.v1alpha1.EmitRequiredResponse\x12i\n" +
	"\fEmitBlocking\x12+.audit.emitter.v1alpha1.EmitBlockingRequest\x1a,.audit.emitter.v1alpha1.EmitBlockingResponse\x12\x87\x01\n" +
	"\x16EmitBlockingBestEffort\x125.audit.emitter.v1alpha1.EmitBlockingBestEffortRequest\x1a6.audit.emitter.v1alpha1.EmitBlockingBestEffortResponse\x12i\n" +
	"\fBuildMessage\x12+.audit.emitter.v1alpha1.BuildMessageRequest\x1a,.audit.emitter.v1alpha1.BuildMessageResponse\x12f\n" +
	"\vSendMessage\x12*.audit.emitter.v1alpha1.SendMessageRequest\x1a+.audit.emitter.v1alpha1.SendMessageResponseB\xf1\x01\n" +
	"\x1acom.audit.emitter.v1alpha1B\fEmitterProtoP\x01ZKgithub.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1;emitterv1alpha1\xa2\x02\x03AEX\xaa\x02\x16Audit.Emitter.V1alpha1\xca\x02\x16Audit\\Emitter\\V1alpha1\xe2\x02\"Audit\\Emitter\\V1alpha1\\GPBMetadata\xea\x02\x18Audit::Emitter::V1alpha1b\x06proto3"

var (
	file_audit_emitter_v1alpha1_emitter_proto_rawDescOnce sync.Once
	file_audit_emitter_v1alpha1_emitter_proto_rawDescData []byte
)

func file_audit_emitter_v1alpha1_emitter_proto_rawDescGZIP() []byte {
	file_audit_emitter_v1alpha1_emitter_proto_rawDescOnce.Do(func() {
		file_audit_emitter_v1alpha1_emitter_proto_rawDescData = protoimpl.X.CompressGZIP(unsafe.Slice(unsafe.StringData(file_audit_emitter_v1alpha1_emitter_proto_rawDesc), len(file_audit_emitter_v1alpha1_emitter_proto_rawDesc)))
	})
	return file_audit_emitter_v1alpha1_emitter_proto_rawDescData
}

var file_audit_emitter_v1alpha1_emitter_proto_enumTypes = make([]protoimpl.EnumInfo, 2)
var file_audit_emitter_v1alpha1_emitter_proto_msgTypes = make([]protoimpl.MessageInfo, 24)
var file_audit_emitter_v1alpha1_emitter_proto_goTypes = []any{
	(Status)(0),                            // 0: audit.emitter.v1alpha1.Status
	(Decision)(0),                          // 1: audit.emitter.v1alpha1.Decision
	(*Action)(nil),                         // 2: audit.emitter.v1alpha1.Action
	(*Subject)(nil),                        // 3: audit.emitter.v1alpha1.Subject
	(*PolicyRef)(nil),                      // 4: audit.emitter.v1alpha1.PolicyRef
	(*Entity)(nil),                         // 5: audit.emitter.v1alpha1.Entity
	(*StringList)(nil),                     // 6: audit.emitter.v1alpha1.StringList
	(*ProductValue)(nil),                   // 7: audit.emitter.v1alpha1.ProductValue
	(*ProductObject)(nil),                  // 8: audit.emitter.v1alpha1.ProductObject
	(*Use)(nil),                            // 9: audit.emitter.v1alpha1.Use
	(*Usage)(nil),                          // 10: audit.emitter.v1alpha1.Usage
	(*CallerLost)(nil),                     // 11: audit.emitter.v1alpha1.CallerLost
	(*Event)(nil),                          // 12: audit.emitter.v1alpha1.Event
	(*EmitRequest)(nil),                    // 13: audit.emitter.v1alpha1.EmitRequest
	(*EmitResponse)(nil),                   // 14: audit.emitter.v1alpha1.EmitResponse
	(*EmitRequiredRequest)(nil),            // 15: audit.emitter.v1alpha1.EmitRequiredRequest
	(*EmitRequiredResponse)(nil),           // 16: audit.emitter.v1alpha1.EmitRequiredResponse
	(*EmitBlockingRequest)(nil),            // 17: audit.emitter.v1alpha1.EmitBlockingRequest
	(*EmitBlockingResponse)(nil),           // 18: audit.emitter.v1alpha1.EmitBlockingResponse
	(*EmitBlockingBestEffortRequest)(nil),  // 19: audit.emitter.v1alpha1.EmitBlockingBestEffortRequest
	(*EmitBlockingBestEffortResponse)(nil), // 20: audit.emitter.v1alpha1.EmitBlockingBestEffortResponse
	(*BuildMessageRequest)(nil),            // 21: audit.emitter.v1alpha1.BuildMessageRequest
	(*BuildMessageResponse)(nil),           // 22: audit.emitter.v1alpha1.BuildMessageResponse
	(*SendMessageRequest)(nil),             // 23: audit.emitter.v1alpha1.SendMessageRequest
	(*SendMessageResponse)(nil),            // 24: audit.emitter.v1alpha1.SendMessageResponse
	nil,                                    // 25: audit.emitter.v1alpha1.ProductObject.MembersEntry
	(*timestamppb.Timestamp)(nil),          // 26: google.protobuf.Timestamp
}
var file_audit_emitter_v1alpha1_emitter_proto_depIdxs = []int32{
	1,  // 0: audit.emitter.v1alpha1.PolicyRef.decision:type_name -> audit.emitter.v1alpha1.Decision
	6,  // 1: audit.emitter.v1alpha1.ProductValue.string_list:type_name -> audit.emitter.v1alpha1.StringList
	8,  // 2: audit.emitter.v1alpha1.ProductValue.object:type_name -> audit.emitter.v1alpha1.ProductObject
	25, // 3: audit.emitter.v1alpha1.ProductObject.members:type_name -> audit.emitter.v1alpha1.ProductObject.MembersEntry
	9,  // 4: audit.emitter.v1alpha1.Usage.uses:type_name -> audit.emitter.v1alpha1.Use
	2,  // 5: audit.emitter.v1alpha1.Event.action:type_name -> audit.emitter.v1alpha1.Action
	0,  // 6: audit.emitter.v1alpha1.Event.status:type_name -> audit.emitter.v1alpha1.Status
	3,  // 7: audit.emitter.v1alpha1.Event.subject:type_name -> audit.emitter.v1alpha1.Subject
	4,  // 8: audit.emitter.v1alpha1.Event.policy:type_name -> audit.emitter.v1alpha1.PolicyRef
	8,  // 9: audit.emitter.v1alpha1.Event.product_object:type_name -> audit.emitter.v1alpha1.ProductObject
	5,  // 10: audit.emitter.v1alpha1.Event.entity:type_name -> audit.emitter.v1alpha1.Entity
	10, // 11: audit.emitter.v1alpha1.Event.usage:type_name -> audit.emitter.v1alpha1.Usage
	26, // 12: audit.emitter.v1alpha1.Event.occurred_at:type_name -> google.protobuf.Timestamp
	11, // 13: audit.emitter.v1alpha1.Event.caller_lost:type_name -> audit.emitter.v1alpha1.CallerLost
	12, // 14: audit.emitter.v1alpha1.EmitRequest.event:type_name -> audit.emitter.v1alpha1.Event
	12, // 15: audit.emitter.v1alpha1.EmitRequiredRequest.event:type_name -> audit.emitter.v1alpha1.Event
	12, // 16: audit.emitter.v1alpha1.EmitBlockingRequest.event:type_name -> audit.emitter.v1alpha1.Event
	12, // 17: audit.emitter.v1alpha1.EmitBlockingBestEffortRequest.event:type_name -> audit.emitter.v1alpha1.Event
	12, // 18: audit.emitter.v1alpha1.BuildMessageRequest.event:type_name -> audit.emitter.v1alpha1.Event
	7,  // 19: audit.emitter.v1alpha1.ProductObject.MembersEntry.value:type_name -> audit.emitter.v1alpha1.ProductValue
	13, // 20: audit.emitter.v1alpha1.EmitterService.Emit:input_type -> audit.emitter.v1alpha1.EmitRequest
	15, // 21: audit.emitter.v1alpha1.EmitterService.EmitRequired:input_type -> audit.emitter.v1alpha1.EmitRequiredRequest
	17, // 22: audit.emitter.v1alpha1.EmitterService.EmitBlocking:input_type -> audit.emitter.v1alpha1.EmitBlockingRequest
	19, // 23: audit.emitter.v1alpha1.EmitterService.EmitBlockingBestEffort:input_type -> audit.emitter.v1alpha1.EmitBlockingBestEffortRequest
	21, // 24: audit.emitter.v1alpha1.EmitterService.BuildMessage:input_type -> audit.emitter.v1alpha1.BuildMessageRequest
	23, // 25: audit.emitter.v1alpha1.EmitterService.SendMessage:input_type -> audit.emitter.v1alpha1.SendMessageRequest
	14, // 26: audit.emitter.v1alpha1.EmitterService.Emit:output_type -> audit.emitter.v1alpha1.EmitResponse
	16, // 27: audit.emitter.v1alpha1.EmitterService.EmitRequired:output_type -> audit.emitter.v1alpha1.EmitRequiredResponse
	18, // 28: audit.emitter.v1alpha1.EmitterService.EmitBlocking:output_type -> audit.emitter.v1alpha1.EmitBlockingResponse
	20, // 29: audit.emitter.v1alpha1.EmitterService.EmitBlockingBestEffort:output_type -> audit.emitter.v1alpha1.EmitBlockingBestEffortResponse
	22, // 30: audit.emitter.v1alpha1.EmitterService.BuildMessage:output_type -> audit.emitter.v1alpha1.BuildMessageResponse
	24, // 31: audit.emitter.v1alpha1.EmitterService.SendMessage:output_type -> audit.emitter.v1alpha1.SendMessageResponse
	26, // [26:32] is the sub-list for method output_type
	20, // [20:26] is the sub-list for method input_type
	20, // [20:20] is the sub-list for extension type_name
	20, // [20:20] is the sub-list for extension extendee
	0,  // [0:20] is the sub-list for field type_name
}

func init() { file_audit_emitter_v1alpha1_emitter_proto_init() }
func file_audit_emitter_v1alpha1_emitter_proto_init() {
	if File_audit_emitter_v1alpha1_emitter_proto != nil {
		return
	}
	file_audit_emitter_v1alpha1_emitter_proto_msgTypes[5].OneofWrappers = []any{
		(*ProductValue_StringValue)(nil),
		(*ProductValue_BoolValue)(nil),
		(*ProductValue_IntValue)(nil),
		(*ProductValue_StringList)(nil),
		(*ProductValue_Object)(nil),
	}
	file_audit_emitter_v1alpha1_emitter_proto_msgTypes[8].OneofWrappers = []any{}
	type x struct{}
	out := protoimpl.TypeBuilder{
		File: protoimpl.DescBuilder{
			GoPackagePath: reflect.TypeOf(x{}).PkgPath(),
			RawDescriptor: unsafe.Slice(unsafe.StringData(file_audit_emitter_v1alpha1_emitter_proto_rawDesc), len(file_audit_emitter_v1alpha1_emitter_proto_rawDesc)),
			NumEnums:      2,
			NumMessages:   24,
			NumExtensions: 0,
			NumServices:   1,
		},
		GoTypes:           file_audit_emitter_v1alpha1_emitter_proto_goTypes,
		DependencyIndexes: file_audit_emitter_v1alpha1_emitter_proto_depIdxs,
		EnumInfos:         file_audit_emitter_v1alpha1_emitter_proto_enumTypes,
		MessageInfos:      file_audit_emitter_v1alpha1_emitter_proto_msgTypes,
	}.Build()
	File_audit_emitter_v1alpha1_emitter_proto = out.File
	file_audit_emitter_v1alpha1_emitter_proto_goTypes = nil
	file_audit_emitter_v1alpha1_emitter_proto_depIdxs = nil
}
