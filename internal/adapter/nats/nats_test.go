package nats

import (
	"context"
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

type fakeJSPublisher struct{ msgs []*nats.Msg }

func (f *fakeJSPublisher) PublishMsg(_ context.Context, msg *nats.Msg, _ ...jetstream.PublishOpt) (*jetstream.PubAck, error) {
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
		return domain.EventMetadata{EventID: uuid.New(), EventType: subj, OccurredAt: now, Producer: "rivendell-forge-commissions", CorrelationID: "req-1"}
	}

	events := []any{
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
	if _, err := EncodeEvent("unsupported"); err == nil {
		t.Fatal("expected error for unsupported event type")
	}
	if err := pub.PublishDLQ(context.Background(), "forge.smiths.v1.onboarded", "decode_error", "cons", 1, []byte("bad")); err != nil {
		t.Fatalf("PublishDLQ: %v", err)
	}
	if len(fake.msgs) != len(events)+1 {
		t.Fatalf("expected %d published msgs, got %d", len(events)+1, len(fake.msgs))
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
	tp, ts := extractTraceHeaders(map[string][]string{"Traceparent": {"00-abc-def-01"}, "tracestate": {"k=v"}})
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
}

func (m *fakeJSMsg) Subject() string        { return m.subject }
func (m *fakeJSMsg) Data() []byte           { return m.data }
func (m *fakeJSMsg) Headers() nats.Header   { return m.headers }
func (m *fakeJSMsg) Ack() error             { m.acked = true; return nil }
func (m *fakeJSMsg) Term() error            { m.termed = true; return nil }
func (m *fakeJSMsg) NakWithDelay(time.Duration) error { m.naked = true; return nil }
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

func TestPullConsumerProcessMessageAckNakAndDLQ(t *testing.T) {
	fakeJS := &fakeJSPublisher{}
	pub := &Publisher{js: fakeJS, commissionsStream: "FORGE_COMMISSIONS", dlqStream: "FORGE_DLQ"}
	spy := &spyEventHandler{}
	cons := NewPullConsumer(nil, ConsumerConfig{Stream: "FORGE_SMITHS", Durable: "d", MaxDeliver: 3, NakDelay: time.Second}, spy, pub, nil)

	validPayload, _ := proto.Marshal(&smithsv1.SmithOnboarded{
		Metadata: &commonv1.EventMetadata{EventId: uuid.NewString(), EventType: "forge.smiths.v1.onboarded"},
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
	failCons := NewPullConsumer(nil, ConsumerConfig{Stream: "FORGE_SMITHS", Durable: "d", MaxDeliver: 3, NakDelay: time.Second}, &failingHandler{err: context.DeadlineExceeded}, pub, nil)
	m3 := &fakeJSMsg{subject: "forge.smiths.v1.onboarded", data: validPayload, headers: nats.Header{}, deliveries: 1}
	failCons.processMessage(context.Background(), m3)
	if !m3.naked {
		t.Fatal("expected NakWithDelay on transient error")
	}

	// 4. Handler error at maxDeliver -> DLQ + Term
	m4 := &fakeJSMsg{subject: "forge.smiths.v1.onboarded", data: validPayload, headers: nats.Header{}, deliveries: 3}
	failCons.processMessage(context.Background(), m4)
	if !m4.termed || len(fakeJS.msgs) != 2 {
		t.Fatalf("expected Term + DLQ on maxDeliver, termed=%v dlq=%d", m4.termed, len(fakeJS.msgs))
	}

	// 5. Decode errors across all subjects + unknown subject + missing metadata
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
