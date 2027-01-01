package conformance

// The cases of a server that serves many callers (record 0052, "Who calls" and "Repeats"). A host that serves one caller gives no
// Target.Callers, and the cases say that they did not check.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"

	"connectrpc.com/connect"

	"atoom.id/transport/gen/atoom/transport/v1alpha1/transportv1alpha1connect"

	"github.com/truvity/audit/emitter"
	pb "github.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1"
)

// The second caller of a server under test: its component, and the one action of the kit's table whose row names it.
const (
	OtherComponent = "kit-other"
	ActionOther    = "kit.other" // API Activity, success and failure
)

// Callers is a second server under test, one that serves many callers. The host starts it with an emitter of CallerConfig for
// each of two components, the component of First being Component and that of Second OtherComponent, with the kit's Rules, a
// message id required for a call with usage (emitterblock.Options.RequireMessageID), and Sink as the transport of both. Each
// client carries whatever the server knows its caller by.
type Callers struct {
	First, Second Client
	Unlisted      Client // a caller that the server does not list
	Sink          *Sink
}

// CallerConfig is the configuration of the emitter of one caller: Config with the caller's component and no release of its own,
// so that every event names its release.
func CallerConfig(tr transportv1alpha1connect.TransportServiceClient, component string) (emitter.Config, error) {
	cfg, err := Config(tr)
	cfg.Component, cfg.Release, cfg.NoRelease = component, "", true
	return cfg, err
}

// callerCases are the cases of a server of many callers.
func callerCases() []Case {
	cases := []Case{
		{Name: "each_caller_writes_as_its_own_component_and_no_other_is_served", Run: eachCallerCase},
		{Name: "an_event_of_a_server_with_no_release_names_its_own", Run: noReleaseCase},
		{Name: "a_use_without_a_message_id_is_refused", Run: useWithoutIDCase},
		{Name: "an_action_of_another_component_is_refused", Run: foreignActionCase},
		{Name: "a_stored_message_of_another_is_refused", Run: foreignMessageCase},
		{Name: "two_callers_at_once_never_share_a_component", Run: atOnceCase},
	}
	for i := range cases {
		run := cases[i].Run
		cases[i].Run = func(ctx context.Context, k *Kit) error {
			if k.callers == nil {
				k.note("not checked: the target gives no callers")
				return nil
			}
			k.callers.Sink.Take()
			return run(ctx, k)
		}
	}
	return cases
}

// ownEvent is an event of the caller's own action, with a release and an id.
func ownEvent(component string) *pb.Event {
	action := ActionCall
	if component == OtherComponent {
		action = ActionOther
	}
	return &pb.Event{
		Action: &pb.Action{Name: action, ClassUid: 6003, ActivityId: 99, ActivityName: "Call"}, Status: pb.Status_STATUS_SUCCESS,
		MessageId: newID(), Release: Release, Caller: "peer-a", Operation: "read",
	}
}

// used is a metered event of the first caller.
func used() *pb.Event {
	m := metered(nil).msg
	m.Release = Release
	return m
}

// An ask is one of the five calls that take an event, through any client.
type ask struct {
	name string
	do   func(context.Context, Client, *pb.Event) error
}

func asks() []ask {
	var out []ask
	for _, c := range calls() {
		out = append(out, ask{c.name, func(ctx context.Context, client Client, e *pb.Event) error {
			return c.do(ctx, &Kit{Client: client}, e)
		}})
	}
	return append(out, ask{"BuildMessage", func(ctx context.Context, client Client, e *pb.Event) error {
		_, err := client.BuildMessage(ctx, connect.NewRequest(&pb.BuildMessageRequest{Event: e}))
		return err
	}})
}

func sendStored(ctx context.Context, client Client, id string, payload []byte) error {
	_, err := client.SendMessage(ctx, connect.NewRequest(&pb.SendMessageRequest{Id: id, Payload: payload}))
	return err
}

// componentOf is the component that a sent message's record names as its actor.
func componentOf(payload []byte) (component, action string, err error) {
	rec, _, err := emitter.SplitPayload(payload)
	if err != nil {
		return "", "", err
	}
	v, err := emitter.ParseJSON(rec)
	if err != nil {
		return "", "", err
	}
	root, _ := v.(map[string]any)
	md, _ := root["metadata"].(map[string]any)
	action, _ = md["event_code"].(string)
	actor, _ := root["actor"].(map[string]any)
	user, _ := actor["user"].(map[string]any)
	uid, _ := user["uid"].(string)
	for _, c := range []string{Component, OtherComponent} {
		if uid == emitter.SenderName(c, Scope) {
			return c, action, nil
		}
	}
	return "", action, errors.New("the actor is no component of the kit's")
}

// sentBy takes the messages of the callers' sink, which must be n, each of the component.
func (k *Kit) sentBy(component string, n int) ([]Sent, error) {
	sent := k.callers.Sink.Take()
	if len(sent) != n {
		return nil, fmt.Errorf("%d messages reached the transport, want %d", len(sent), n)
	}
	for _, s := range sent {
		got, _, err := componentOf(s.Payload)
		if err != nil {
			return nil, err
		}
		if got != component {
			return nil, fmt.Errorf("a message of %q went out under %q", component, got)
		}
	}
	return sent, nil
}

func eachCallerCase(ctx context.Context, k *Kit) error {
	c := k.callers
	for component, client := range map[string]Client{Component: c.First, OtherComponent: c.Second} {
		for _, a := range asks() {
			if err := a.do(ctx, client, ownEvent(component)); err != nil {
				return fmt.Errorf("%s of %s: %w", a.name, component, err)
			}
		}
		if _, err := k.sentBy(component, len(calls())); err != nil {
			return err
		}
		built, err := client.BuildMessage(ctx, connect.NewRequest(&pb.BuildMessageRequest{Event: ownEvent(component)}))
		if err != nil {
			return fmt.Errorf("BuildMessage of %s: %w", component, err)
		}
		if err := sendStored(ctx, client, built.Msg.GetMessageId(), built.Msg.GetPayload()); err != nil {
			return fmt.Errorf("SendMessage of %s: %w", component, err)
		}
		sent, err := k.sentBy(component, 1)
		if err != nil {
			return err
		}
		if !bytes.Equal(sent[0].Payload, built.Msg.GetPayload()) || sent[0].ID != built.Msg.GetMessageId() || !sent[0].Blocking {
			return fmt.Errorf("SendMessage of %s: the message is not the one that was given, sent as a blocking one", component)
		}
	}
	for _, a := range asks() {
		err := a.do(ctx, c.Unlisted, ownEvent(Component))
		if e := refused(a.name+" of an unlisted caller", err, connect.CodePermissionDenied, "caller", ""); e != nil {
			return e
		}
	}
	e := ownEvent(Component)
	built, err := c.First.BuildMessage(ctx, connect.NewRequest(&pb.BuildMessageRequest{Event: e}))
	if err != nil {
		return err
	}
	err = sendStored(ctx, c.Unlisted, built.Msg.GetMessageId(), built.Msg.GetPayload())
	if e := refused("SendMessage of an unlisted caller", err, connect.CodePermissionDenied, "caller", ""); e != nil {
		return e
	}
	_, err = k.sentBy(Component, 0)
	return err
}

func noReleaseCase(ctx context.Context, k *Kit) error {
	for _, a := range asks() {
		e := ownEvent(Component)
		e.Release = ""
		err := a.do(ctx, k.callers.First, e)
		if e := refused(a.name+" without a release", err, connect.CodeInvalidArgument, "schema", "release"); e != nil {
			return e
		}
	}
	_, err := k.sentBy(Component, 0)
	return err
}

func useWithoutIDCase(ctx context.Context, k *Kit) error {
	for _, a := range asks() {
		e := used()
		e.MessageId = ""
		err := a.do(ctx, k.callers.First, e)
		if e := refused(a.name+" with usage and no id", err, connect.CodeFailedPrecondition, "message_id", "message_id"); e != nil {
			return e
		}
	}
	if _, err := k.sentBy(Component, 0); err != nil {
		return err
	}
	// With its id the use goes out, and a repeat of it is the same message.
	e := used()
	for range 2 {
		if _, err := k.callers.First.EmitRequired(ctx, connect.NewRequest(&pb.EmitRequiredRequest{Event: e})); err != nil {
			return fmt.Errorf("a use with its id: %w", err)
		}
	}
	sent, err := k.sentBy(Component, 2)
	if err != nil {
		return err
	}
	if sent[0].ID != e.GetMessageId() || sent[1].ID != e.GetMessageId() {
		return errors.New("a repeated use went out under another id")
	}
	// An event without usage may come without an id.
	plain := ownEvent(Component)
	plain.MessageId = ""
	if _, err := k.callers.First.EmitRequired(ctx, connect.NewRequest(&pb.EmitRequiredRequest{Event: plain})); err != nil {
		return fmt.Errorf("an event without usage and without an id: %w", err)
	}
	_, err = k.sentBy(Component, 1)
	return err
}

func foreignActionCase(ctx context.Context, k *Kit) error {
	const tenant = "kit-foreign"
	for _, a := range asks() {
		e := ownEvent(OtherComponent)
		e.Tenant = tenant
		err := a.do(ctx, k.callers.First, e)
		if e := refused(a.name+" of another component's action", err, connect.CodePermissionDenied, "rule", "action"); e != nil {
			return e
		}
	}
	if _, err := k.sentBy(Component, 0); err != nil {
		return err
	}
	// The two best-effort calls lost a fact each, and the caller's next record of the tenant says so.
	e := ownEvent(Component)
	e.Tenant = tenant
	if _, err := k.callers.First.EmitRequired(ctx, connect.NewRequest(&pb.EmitRequiredRequest{Event: e})); err != nil {
		return err
	}
	sent, err := k.sentBy(Component, 1)
	if err != nil {
		return err
	}
	total, err := lostTotal(sent[0].Payload)
	if err != nil {
		return err
	}
	if total < 2 {
		return fmt.Errorf("the record counts %d lost facts, want the 2 refused ones", total)
	}
	return nil
}

// stored builds, with the library, a message of an emitter that differs from the first caller's by what change does.
func (k *Kit) stored(ctx context.Context, change func(*emitter.Config), action string) (string, []byte, error) {
	cfg, err := CallerConfig(&Sink{}, Component)
	if err != nil {
		return "", nil, err
	}
	change(&cfg)
	e, err := emitter.New(cfg)
	if err != nil {
		return "", nil, err
	}
	payload, id, err := e.Message(ctx, emitter.Event{
		Action: emitter.Action{Name: action, ClassUID: 6003, ActivityID: 99, ActivityName: "Call"}, Status: emitter.StatusSuccess,
		MessageID: newID(), Release: Release, Caller: "peer-a", Operation: "read",
	})
	return id, payload, err
}

func foreignMessageCase(ctx context.Context, k *Kit) error {
	first := k.callers.First
	type message struct {
		what    string
		field   string
		id      string
		payload []byte
	}
	var messages []message
	for _, m := range []struct {
		what, field, action string
		change              func(*emitter.Config)
	}{
		{"another component's message", "actor.user.uid", ActionOther, func(c *emitter.Config) { c.Component = OtherComponent }},
		{"another component's name on an own action", "actor.user.uid", ActionCall, func(c *emitter.Config) { c.Component = OtherComponent }},
		{"another component's action", "metadata.event_code", ActionOther, func(*emitter.Config) {}},
		{"another product's message", "metadata.product.name", ActionCall, func(c *emitter.Config) { c.Product = "kit-elsewhere" }},
		{"another scope's message", "metadata.log_name", ActionCall, func(c *emitter.Config) { c.Scope = "kit-elsewhere" }},
	} {
		id, payload, err := k.stored(ctx, m.change, m.action)
		if err != nil {
			return fmt.Errorf("%s: %w", m.what, err)
		}
		messages = append(messages, message{m.what, m.field, id, payload})
	}
	// The usage events of an own record, under another component's name.
	built, err := first.BuildMessage(ctx, connect.NewRequest(&pb.BuildMessageRequest{Event: used()}))
	if err != nil {
		return err
	}
	rec, events, err := emitter.SplitPayload(built.Msg.GetPayload())
	if err != nil || len(events) == 0 {
		return fmt.Errorf("the built use has no usage events: %w", err)
	}
	last := len(events) - 1
	events[last] = bytes.Replace(events[last], []byte(`"source":"`+Component+`"`), []byte(`"source":"`+OtherComponent+`"`), 1)
	payload, err := emitter.EncodePayload(rec, events)
	if err != nil {
		return err
	}
	messages = append(messages, message{"a usage event of another component", "usage.source", built.Msg.GetMessageId(), payload})
	for _, m := range messages {
		if e := refused(m.what, sendStored(ctx, first, m.id, m.payload), connect.CodePermissionDenied, "rule", m.field); e != nil {
			return e
		}
	}
	if _, err := k.sentBy(Component, 0); err != nil {
		return err
	}
	if err := sendStored(ctx, first, built.Msg.GetMessageId(), built.Msg.GetPayload()); err != nil {
		return fmt.Errorf("the caller's own use: %w", err)
	}
	sent, err := k.sentBy(Component, 1)
	if err != nil {
		return err
	}
	if !bytes.Equal(sent[0].Payload, built.Msg.GetPayload()) {
		return errors.New("the bytes sent are not those that were given")
	}
	return nil
}

func atOnceCase(ctx context.Context, k *Kit) error {
	const each = 25
	clients := map[string]Client{Component: k.callers.First, OtherComponent: k.callers.Second}
	actions := map[string]string{Component: ActionCall, OtherComponent: ActionOther}
	var wg sync.WaitGroup
	errs := make(chan error, 2*each)
	for component, client := range clients {
		other := Component
		if component == Component {
			other = OtherComponent
		}
		for range each {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := client.EmitRequired(ctx, connect.NewRequest(&pb.EmitRequiredRequest{Event: ownEvent(component)})); err != nil {
					errs <- fmt.Errorf("EmitRequired of %s: %w", component, err)
					return
				}
				built, err := client.BuildMessage(ctx, connect.NewRequest(&pb.BuildMessageRequest{Event: ownEvent(component)}))
				if err != nil {
					errs <- fmt.Errorf("BuildMessage of %s: %w", component, err)
					return
				}
				if err := sendStored(ctx, client, built.Msg.GetMessageId(), built.Msg.GetPayload()); err != nil {
					errs <- fmt.Errorf("SendMessage of %s: %w", component, err)
					return
				}
				// The other caller's client is refused the same message.
				err = sendStored(ctx, clients[other], built.Msg.GetMessageId(), built.Msg.GetPayload())
				if e := refused("SendMessage of the other's message", err, connect.CodePermissionDenied, "rule", "actor.user.uid"); e != nil {
					errs <- e
				}
			}()
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		return err
	}
	sent := k.callers.Sink.Take()
	if len(sent) != 4*each {
		return fmt.Errorf("%d messages reached the transport, want %d", len(sent), 4*each)
	}
	count := map[string]int{}
	for _, s := range sent {
		component, action, err := componentOf(s.Payload)
		if err != nil {
			return err
		}
		if actions[component] != action {
			return fmt.Errorf("a call of one caller went out under the component of the other")
		}
		count[component]++
	}
	if count[Component] != 2*each || count[OtherComponent] != 2*each {
		return fmt.Errorf("the messages are %d and %d of the two callers, want %d each", count[Component], count[OtherComponent], 2*each)
	}
	return nil
}
