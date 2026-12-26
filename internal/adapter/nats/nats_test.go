package nats

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
	commonv1 "github.com/rojoherrero/rivendell-forge-commissions/internal/gen/proto/forge/common/v1"
	materialsv1 "github.com/rojoherrero/rivendell-forge-commissions/internal/gen/proto/forge/materials/v1"
	smithsv1 "github.com/rojoherrero/rivendell-forge-commissions/internal/gen/proto/forge/smiths/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type fakeJSPublisher struct {
	msgs []*nats.Msg
	err  error
}

func (f *fakeJSPublisher) PublishMsg(_ context.Context, msg *nats.Msg, _ ...jetstream.PublishOpt) (*jetstream.PubAck, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.msgs = append(f.msgs, msg)
	return &jetstream.PubAck{Stream: "FORGE_COMMISSIONS", Sequence: 1}, nil
}

type spyEventHandler struct {
	onboarded   int
	profile     int
	avail       int
	deactivated int
	released    int
}

func (s *spyEventHandler) HandleSmithOnboarded(context.Context, string, domain.SmithOnboardedEvent) error {
	s.onboarded++
	return nil
}
func (s *spyEventHandler) HandleSmithProfileUpdated(context.Context, string, domain.SmithProfileUpdatedEvent) error {
	s.profile++
	return nil
}
func (s *spyEventHandler) HandleSmithAvailabilityChanged(context.Context, string, domain.SmithAvailabilityChangedEvent) error {
	s.avail++
	return nil
}
func (s *spyEventHandler) HandleSmithDeactivated(context.Context, string, domain.SmithDeactivatedEvent) error {
	s.deactivated++
	return nil
}
func (s *spyEventHandler) HandleMaterialsReleased(context.Context, string, domain.MaterialsReleasedEvent) error {
	s.released++
	return nil
}

func TestEncodeAllCommissionEventsAndPublish(t *testing.T) {
	now := time.Now().UTC()
	cid, pid, sid, rid, mid := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	meta := func(subj string) domain.EventMetadata {
		return domain.EventMetadata{
			EventID:       uuid.New(),
			EventType:     subj,
			OccurredAt:    now,
			Producer:      "rivendell-forge-commissions",
			CorrelationID: "req-1",
			CausationID:   "cause-1",
		}
	}

	events := []domain.DomainEvent{
		domain.CommissionSubmittedEvent{Metadata: meta(domain.SubjectCommissionSubmitted), CommissionID: cid, PatronID: pid, Title: "Blade", ItemCategory: domain.CategoryBlades, Priority: domain.PriorityRoyal, RequiredMaterials: []domain.MaterialRequirement{{MaterialID: mid, Quantity: 2}}},
		domain.CommissionQuotedEvent{Metadata: meta(domain.SubjectCommissionQuoted), CommissionID: cid, PatronID: pid, QuotedAmount: 500, QuotedCurrency: "silver_pieces", QuotedAt: now},
		domain.CommissionApprovedEvent{Metadata: meta(domain.SubjectCommissionApproved), CommissionID: cid, PatronID: pid, ApprovedBy: sid, AssignedSmithID: &sid, ReservationID: &rid, ReservationKey: "k"},
		domain.CommissionAssignedEvent{Metadata: meta(domain.SubjectCommissionAssigned), CommissionID: cid, AssignedSmithID: sid},
		domain.CommissionStartedEvent{Metadata: meta(domain.SubjectCommissionStarted), CommissionID: cid, AssignedSmithID: sid, ReservationID: &rid},
		domain.CommissionCompletedEvent{Metadata: meta(domain.SubjectCommissionCompleted), CommissionID: cid, PatronID: pid, AssignedSmithID: sid, CompletionNotes: "Done"},
		domain.CommissionCancelledEvent{Metadata: meta(domain.SubjectCommissionCancelled), CommissionID: cid, PatronID: pid, PreviousStatus: domain.StatusApproved, ReservationID: &rid, Reason: "no"},
		domain.CommissionMaterialsExpiredEvent{Metadata: meta(domain.SubjectCommissionMaterialsExpired), CommissionID: cid, ReservationID: rid, ReservationKey: "k", Reason: "ttl"},
	}

	fake := &fakeJSPublisher{}
	pub := &Publisher{js: fake, commissionsStream: "FORGE_COMMISSIONS", dlqStream: "FORGE_DLQ"}

	for _, ev := range events {
		enc, err := EncodeEvent(ev)
		if err != nil || len(enc.Payload) == 0 {
			t.Fatalf("EncodeEvent(%T): err=%v", ev, err)
		}
		if err := pub.PublishRaw(context.Background(), enc.Subject, enc.EventID.String(), enc.CorrelationID, enc.CausationID, enc.Payload); err != nil {
			t.Fatalf("PublishRaw: %v", err)
		}
	}
	if _, err := EncodeEvent(nil); err == nil {
		t.Fatal("expected error for nil event")
	}
	if err := pub.PublishDLQ(context.Background(), "forge.smiths.v1.onboarded", "decode_error", "cons", 1, []byte("bad")); err != nil {
		t.Fatalf("PublishDLQ: %v", err)
	}
	if len(fake.msgs) != len(events)+1 {
		t.Fatalf("expected %d published msgs, got %d", len(events)+1, len(fake.msgs))
	}

	// Publish error paths
	fake.err = errors.New("nats down")
	if err := pub.PublishRaw(context.Background(), "s", "id", "c", "cause", []byte("x")); err == nil {
		t.Fatal("expected PublishRaw error")
	}
	if err := pub.PublishDLQ(context.Background(), "s", "r", "cons", 1, []byte("x")); err == nil {
		t.Fatal("expected PublishDLQ error")
	}
}

func TestDispatchInboundEventsAndHeaders(t *testing.T) {
	spy := &spyEventHandler{}
	now := timestamppb.New(time.Now().UTC())
	mkMeta := func(typ string) *commonv1.EventMetadata {
		return &commonv1.EventMetadata{EventId: uuid.NewString(), EventType: typ, OccurredAt: now, CorrelationId: "c-1"}
	}

	b1, _ := proto.Marshal(&smithsv1.SmithOnboarded{Metadata: mkMeta("forge.smiths.v1.onboarded"), IdentityId: uuid.NewString(), DisplayName: "Telchar", Rank: smithsv1.Rank_RANK_MASTER, Availability: smithsv1.Availability_AVAILABILITY_AVAILABLE})
	b2, _ := proto.Marshal(&smithsv1.SmithProfileUpdated{Metadata: mkMeta("forge.smiths.v1.profile_updated"), IdentityId: uuid.NewString(), DisplayName: "Telchar", Rank: smithsv1.Rank_RANK_JOURNEYMAN, Specialties: []smithsv1.Specialty{smithsv1.Specialty_SPECIALTY_BLADES, smithsv1.Specialty_SPECIALTY_MITHRIL_WORK}})
	b3, _ := proto.Marshal(&smithsv1.SmithAvailabilityChanged{Metadata: mkMeta("forge.smiths.v1.availability_changed"), IdentityId: uuid.NewString(), CurrentAvailability: smithsv1.Availability_AVAILABILITY_FORGING})
	b4, _ := proto.Marshal(&smithsv1.SmithDeactivated{Metadata: mkMeta("forge.smiths.v1.deactivated"), IdentityId: uuid.NewString(), Reason: "retired"})
	b5, _ := proto.Marshal(&materialsv1.MaterialsReleased{Metadata: mkMeta("forge.materials.v1.released"), ReservationId: uuid.NewString(), CommissionId: uuid.NewString(), Expired: true, Reason: "ttl"})

	for _, tc := range []struct {
		subj string
		data []byte
	}{
		{"forge.smiths.v1.onboarded", b1},
		{"forge.smiths.v1.profile_updated", b2},
		{"forge.smiths.v1.availability_changed", b3},
		{"forge.smiths.v1.deactivated", b4},
		{"forge.materials.v1.released", b5},
	} {
		decErr, hErr := DispatchEvent(context.Background(), tc.subj, tc.data, spy)
		if decErr != nil || hErr != nil {
			t.Fatalf("DispatchEvent(%s): decErr=%v hErr=%v", tc.subj, decErr, hErr)
		}
	}
	if spy.onboarded != 1 || spy.profile != 1 || spy.avail != 1 || spy.deactivated != 1 || spy.released != 1 {
		t.Fatalf("unexpected spy counts: %+v", spy)
	}
	if decErr, _ := DispatchEvent(context.Background(), "forge.smiths.v1.onboarded", []byte{0xff, 0xff}, spy); decErr == nil {
		t.Fatal("expected decode error for corrupt bytes")
	}

	// Bad UUID / missing metadata fields in valid protobuf messages
	badOnb, _ := proto.Marshal(&smithsv1.SmithOnboarded{Metadata: mkMeta("forge.smiths.v1.onboarded"), IdentityId: "bad-uuid"})
	badProf, _ := proto.Marshal(&smithsv1.SmithProfileUpdated{Metadata: mkMeta("forge.smiths.v1.profile_updated"), IdentityId: "bad-uuid"})
	badAvail, _ := proto.Marshal(&smithsv1.SmithAvailabilityChanged{Metadata: mkMeta("forge.smiths.v1.availability_changed"), IdentityId: "bad-uuid"})
	badDeact, _ := proto.Marshal(&smithsv1.SmithDeactivated{Metadata: mkMeta("forge.smiths.v1.deactivated"), IdentityId: "bad-uuid"})
	badRelRes, _ := proto.Marshal(&materialsv1.MaterialsReleased{Metadata: mkMeta("forge.materials.v1.released"), ReservationId: "bad-uuid", CommissionId: uuid.NewString()})
	noMetaRel, _ := proto.Marshal(&materialsv1.MaterialsReleased{ReservationId: uuid.NewString()})
	for _, tc := range []struct {
		subj string
		data []byte
	}{
		{"forge.smiths.v1.onboarded", badOnb},
		{"forge.smiths.v1.profile_updated", badProf},
		{"forge.smiths.v1.availability_changed", badAvail},
		{"forge.smiths.v1.deactivated", badDeact},
		{"forge.materials.v1.released", badRelRes},
		{"forge.materials.v1.released", noMetaRel},
	} {
		if decErr, _ := DispatchEvent(context.Background(), tc.subj, tc.data, spy); decErr == nil {
			t.Fatalf("expected decode error on bad payload for %s", tc.subj)
		}
	}

	tp, ts := extractTraceHeaders(map[string][]string{"Traceparent": {"00-abc-def-01"}, "tracestate": {"k=v"}, "empty": {}})
	if tp != "00-abc-def-01" || ts != "k=v" {
		t.Fatalf("unexpected trace headers: tp=%q ts=%q", tp, ts)
	}

	// Cover all enum mappings cleanly
	for _, cat := range []domain.ItemCategory{
		domain.CategoryBlades, domain.CategoryArmor, domain.CategoryMithrilWork,
		domain.CategoryRunesmithing, domain.CategoryJewelry, domain.CategoryArcheryFletching,
		domain.CategoryRestoration, "unknown",
	} {
		_ = toProtoCategory(cat)
	}
	for _, p := range []domain.Priority{domain.PriorityStandard, domain.PriorityUrgent, domain.PriorityRoyal, "unknown"} {
		_ = toProtoPriority(p)
	}
	for _, r := range []smithsv1.Rank{smithsv1.Rank_RANK_APPRENTICE, smithsv1.Rank_RANK_JOURNEYMAN, smithsv1.Rank_RANK_MASTER} {
		_ = decodeRank(r)
	}
	for _, a := range []smithsv1.Availability{smithsv1.Availability_AVAILABILITY_AVAILABLE, smithsv1.Availability_AVAILABILITY_FORGING, smithsv1.Availability_AVAILABILITY_RESTING, smithsv1.Availability_AVAILABILITY_UNAVAILABLE} {
		_ = decodeAvailability(a)
	}
	for _, sp := range []smithsv1.Specialty{
		smithsv1.Specialty_SPECIALTY_BLADES, smithsv1.Specialty_SPECIALTY_ARMOR, smithsv1.Specialty_SPECIALTY_MITHRIL_WORK,
		smithsv1.Specialty_SPECIALTY_RUNESMITHING, smithsv1.Specialty_SPECIALTY_JEWELRY, smithsv1.Specialty_SPECIALTY_ARCHERY_FLETCHING,
		smithsv1.Specialty_SPECIALTY_RESTORATION, smithsv1.Specialty_SPECIALTY_UNSPECIFIED,
	} {
		_ = decodeSpecialty(sp)
	}
}

type fakeJSMsg struct {
	jetstream.Msg
	subject    string
	data       []byte
	headers    nats.Header
	deliveries uint64
	acked      bool
	termed     bool
	naked      bool
	nakDelay   time.Duration
}

func (m *fakeJSMsg) Subject() string      { return m.subject }
func (m *fakeJSMsg) Data() []byte         { return m.data }
func (m *fakeJSMsg) Headers() nats.Header { return m.headers }
func (m *fakeJSMsg) Ack() error           { m.acked = true; return nil }
func (m *fakeJSMsg) Term() error          { m.termed = true; return nil }
func (m *fakeJSMsg) NakWithDelay(d time.Duration) error {
	m.naked = true
	m.nakDelay = d
	return nil
}
func (m *fakeJSMsg) Metadata() (*jetstream.MsgMetadata, error) {
	return &jetstream.MsgMetadata{NumDelivered: m.deliveries}, nil
}

type failingHandler struct {
	spyEventHandler
	err error
}

func (f *failingHandler) HandleSmithOnboarded(context.Context, string, domain.SmithOnboardedEvent) error {
	return f.err
}

func TestPullConsumerProcessMessageAckNakDLQAndDLQFailure(t *testing.T) {
	fakeJS := &fakeJSPublisher{}
	pub := &Publisher{js: fakeJS, commissionsStream: "FORGE_COMMISSIONS", dlqStream: "FORGE_DLQ"}
	spy := &spyEventHandler{}
	cons := NewPullConsumer(nil, ConsumerConfig{Stream: "FORGE_SMITHS", Durable: "d"}, spy, pub, nil)

	validPayload, _ := proto.Marshal(&smithsv1.SmithOnboarded{
		Metadata:   &commonv1.EventMetadata{EventId: uuid.NewString(), EventType: "forge.smiths.v1.onboarded"},
		IdentityId: uuid.NewString(), DisplayName: "Elrond",
	})

	// 1. Happy path -> Ack
	m1 := &fakeJSMsg{subject: "forge.smiths.v1.onboarded", data: validPayload, headers: nats.Header{}, deliveries: 1}
	cons.processMessage(context.Background(), m1)
	if !m1.acked {
		t.Fatal("expected Ack on valid message")
	}

	// 2. Corrupt payload -> DLQ + Term
	m2 := &fakeJSMsg{subject: "forge.smiths.v1.onboarded", data: []byte{0xff, 0xff}, headers: nats.Header{}, deliveries: 1}
	cons.processMessage(context.Background(), m2)
	if !m2.termed || len(fakeJS.msgs) != 1 {
		t.Fatalf("expected Term + DLQ on decode error, termed=%v dlq=%d", m2.termed, len(fakeJS.msgs))
	}

	// 3. Transient handler error below maxDeliver -> NakWithDelay
	failCons := NewPullConsumer(nil, ConsumerConfig{Stream: "FORGE_SMITHS", Durable: "d", MaxDeliver: 3, NakDelay: 500 * time.Millisecond}, &failingHandler{err: context.DeadlineExceeded}, pub, nil)
	m3 := &fakeJSMsg{subject: "forge.smiths.v1.onboarded", data: validPayload, headers: nats.Header{}, deliveries: 1}
	failCons.processMessage(context.Background(), m3)
	if !m3.naked || m3.termed || m3.nakDelay != 500*time.Millisecond {
		t.Fatalf("expected NakWithDelay(500ms) on transient error, got naked=%v termed=%v delay=%v", m3.naked, m3.termed, m3.nakDelay)
	}

	// 4. Handler error at maxDeliver -> DLQ + Term
	m4 := &fakeJSMsg{subject: "forge.smiths.v1.onboarded", data: validPayload, headers: nats.Header{}, deliveries: 3}
	failCons.processMessage(context.Background(), m4)
	if !m4.termed || len(fakeJS.msgs) != 2 {
		t.Fatalf("expected Term + DLQ on maxDeliver, termed=%v dlq=%d", m4.termed, len(fakeJS.msgs))
	}

	// 5. DLQ publish failure -> MUST call NakWithDelay and MUST NOT call Term (both decode_error & max_deliver_exceeded)
	fakeJS.err = errors.New("dlq unavailable")
	m5 := &fakeJSMsg{subject: "forge.smiths.v1.onboarded", data: []byte{0xff, 0xff}, headers: nats.Header{}, deliveries: 1}
	failCons.processMessage(context.Background(), m5)
	if m5.termed || !m5.naked || m5.nakDelay != 500*time.Millisecond {
		t.Fatalf("expected NakWithDelay and NOT Term on decode DLQ failure, termed=%v naked=%v delay=%v", m5.termed, m5.naked, m5.nakDelay)
	}
	m6 := &fakeJSMsg{subject: "forge.smiths.v1.onboarded", data: validPayload, headers: nats.Header{}, deliveries: 3}
	failCons.processMessage(context.Background(), m6)
	if m6.termed || !m6.naked {
		t.Fatalf("expected NakWithDelay and NOT Term on max_deliver DLQ failure, termed=%v naked=%v", m6.termed, m6.naked)
	}
	fakeJS.err = nil

	// 6. Decode errors across all subjects + unknown subject + missing metadata
	for _, subj := range []string{
		"forge.smiths.v1.profile_updated",
		"forge.smiths.v1.availability_changed",
		"forge.smiths.v1.deactivated",
		"forge.materials.v1.released",
		"forge.unknown.v1.event",
	} {
		if decErr, _ := DispatchEvent(context.Background(), subj, []byte{0xff, 0xfe}, spy); decErr == nil {
			t.Fatalf("expected decode error for %s", subj)
		}
	}
	if _, err := parseEventID(nil); err == nil {
		t.Fatal("expected error for nil metadata")
	}
	if _, err := parseEventID(&commonv1.EventMetadata{EventId: "not-a-uuid"}); err == nil {
		t.Fatal("expected error for bad event uuid")
	}
	if !metaTime(nil).IsZero() {
		t.Fatal("expected zero time for nil metadata")
	}
	_ = NewPublisher(nil, "FORGE_COMMISSIONS", "FORGE_DLQ")
}

// Fake JetStream interfaces for testing Run(ctx), ensureConsumer, and EnsureStreams.

type fakeConsumeContext struct {
	jetstream.ConsumeContext
	closedCh chan struct{}
	drained  atomic.Bool
}

func (c *fakeConsumeContext) Closed() <-chan struct{} { return c.closedCh }
func (c *fakeConsumeContext) Drain()                  { c.drained.Store(true) }

type fakeConsumer struct {
	jetstream.Consumer
	consumeCalls atomic.Int32
	failFirst    bool
	contexts     []*fakeConsumeContext
	onConsume    func(attempt int32, handler jetstream.MessageHandler)
}

func (c *fakeConsumer) Consume(handler jetstream.MessageHandler, _ ...jetstream.PullConsumeOpt) (jetstream.ConsumeContext, error) {
	n := c.consumeCalls.Add(1)
	if c.failFirst && n == 1 {
		return nil, errors.New("transient consume error")
	}
	cc := &fakeConsumeContext{closedCh: make(chan struct{})}
	c.contexts = append(c.contexts, cc)
	if c.onConsume != nil {
		c.onConsume(n, handler)
	}
	return cc, nil
}

type fakeStream struct {
	jetstream.Stream
	lastCfg  jetstream.ConsumerConfig
	consumer *fakeConsumer
}

func (s *fakeStream) CreateOrUpdateConsumer(_ context.Context, cfg jetstream.ConsumerConfig) (jetstream.Consumer, error) {
	s.lastCfg = cfg
	return s.consumer, nil
}

type fakeJetStream struct {
	jetstream.JetStream
	streamCalls   atomic.Int32
	failStream1st bool
	stream        *fakeStream
	createErrOn   int
	createCalls   int
}

func (j *fakeJetStream) Stream(context.Context, string) (jetstream.Stream, error) {
	n := j.streamCalls.Add(1)
	if j.failStream1st && n == 1 {
		return nil, errors.New("stream not yet created")
	}
	return j.stream, nil
}

func (j *fakeJetStream) CreateOrUpdateStream(_ context.Context, _ jetstream.StreamConfig) (jetstream.Stream, error) {
	j.createCalls++
	if j.createErrOn > 0 && j.createCalls == j.createErrOn {
		return nil, errors.New("stream create error")
	}
	return j.stream, nil
}

func TestPullConsumerRunReconnectDrainAndEnsureStreams(t *testing.T) {
	reconnected := make(chan struct{})
	fc := &fakeConsumer{failFirst: true}
	fs := &fakeStream{consumer: fc}
	fjs := &fakeJetStream{failStream1st: true, stream: fs}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	fc.onConsume = func(attempt int32, _ jetstream.MessageHandler) {
		switch attempt {
		case 2:
			// Simulate unexpected closure on first active Consume -> triggers reconnect!
			close(fc.contexts[0].closedCh)
		case 3:
			// Reconnected cleanly! Signal test to cancel ctx and verify Drain().
			close(reconnected)
		}
	}

	cons := NewPullConsumer(fjs, ConsumerConfig{
		Stream:        "FORGE_SMITHS",
		Durable:       "commissions-smiths",
		FilterSubject: "forge.smiths.v1.>",
		MaxDeliver:    5,
		NakDelay:      10 * time.Millisecond,
	}, &spyEventHandler{}, nil, nil)
	cons.retryDelay = 5 * time.Millisecond

	done := make(chan struct{})
	go func() {
		cons.Run(ctx)
		close(done)
	}()

	select {
	case <-reconnected:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for PullConsumer reconnect after cc.Closed()")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for PullConsumer.Run to exit on ctx cancel")
	}

	// Verify MaxDeliver retry cushion (+3) and cc.Drain() called on shutdown
	if fs.lastCfg.MaxDeliver != 8 {
		t.Fatalf("expected JetStream MaxDeliver=8 (5+3), got %d", fs.lastCfg.MaxDeliver)
	}
	if len(fc.contexts) < 2 || !fc.contexts[len(fc.contexts)-1].drained.Load() {
		t.Fatalf("expected cc.Drain() to be called on shutdown, contexts=%d", len(fc.contexts))
	}

	// EnsureStreams happy & error branches
	if err := EnsureStreams(context.Background(), fjs, "FORGE_COMMISSIONS", "FORGE_DLQ"); err != nil {
		t.Fatalf("EnsureStreams ok: %v", err)
	}
	fjs.createCalls = 0
	fjs.createErrOn = 1
	if err := EnsureStreams(context.Background(), fjs, "FORGE_COMMISSIONS", "FORGE_DLQ"); err == nil {
		t.Fatal("expected error on commissions stream creation failure")
	}
	fjs.createCalls = 0
	fjs.createErrOn = 2
	if err := EnsureStreams(context.Background(), fjs, "FORGE_COMMISSIONS", "FORGE_DLQ"); err == nil {
		t.Fatal("expected error on DLQ stream creation failure")
	}
}
