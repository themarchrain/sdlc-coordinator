package admin

import (
	"context"
	"strings"
	"testing"
	"time"

	"sdlc-coordinator/internal/i18n"
	"sdlc-coordinator/internal/model"
)

func TestTaskTimelineLocalizesGeneratedText(t *testing.T) {
	service, db := newQueryServiceTestDB(t)
	seedTimelineEntities(t, db, "task-timeline")

	requestedAt := time.Date(2026, 8, 7, 9, 10, 0, 0, time.UTC)
	if err := db.Create(&model.StopRequest{
		StopID: "stop-timeline", DedupeKey: "stop-timeline", Scope: model.StopScopeTask, TaskID: "task-timeline",
		RequestedBy: "admin", RequestedAt: requestedAt, Reason: "上游维护窗口", ReasonCode: "manual_stop",
		DeliveryStatus: model.StopDeliveryConfirmed,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.TaskRecovery{
		RecoveryID: "recovery-timeline", TaskID: "task-timeline", RequestID: "request-timeline", RequestHash: "hash",
		SourceGeneration: 0, TargetGeneration: 1, BlockRevision: "revision", SourceRunID: "run-timeline",
		RequestedBy: "17", RequestedAt: requestedAt, Reason: "重试外部暂时故障",
		RiskAcknowledged: true, Classification: "transient", AttemptCountBefore: 2, CycleMaxAttempts: 3,
	}).Error; err != nil {
		t.Fatal(err)
	}

	chinese, err := service.TaskTimeline(context.Background(), "task-timeline")
	if err != nil {
		t.Fatalf("read default timeline: %v", err)
	}
	english, err := service.TaskTimeline(i18n.WithLocale(context.Background(), i18n.EN), "task-timeline")
	if err != nil {
		t.Fatalf("read english timeline: %v", err)
	}

	if len(chinese) != len(english) {
		t.Fatalf("localization changed the event count: %d / %d", len(chinese), len(english))
	}
	for index := range chinese {
		left, right := chinese[index], english[index]
		if left.EventID != right.EventID || !left.OccurredAt.Equal(right.OccurredAt) ||
			left.Category != right.Category || left.Action != right.Action || left.Status != right.Status {
			t.Fatalf("localization changed event identity or order at %d: %#v / %#v", index, left, right)
		}
	}

	createdZH := timelineEventByID(t, chinese, "timeline:task:task-timeline:created")
	createdEN := timelineEventByID(t, english, "timeline:task:task-timeline:created")
	if createdZH.Title != "Task 已创建" || createdEN.Title != "Task created" {
		t.Fatalf("task creation title = %q / %q", createdZH.Title, createdEN.Title)
	}
	if createdEN.EventID != createdZH.EventID || !createdEN.OccurredAt.Equal(createdZH.OccurredAt) || createdEN.Summary != createdZH.Summary {
		t.Fatalf("localized event changed its identity unexpectedly: %#v / %#v", createdZH, createdEN)
	}

	stopZH := timelineEventByID(t, chinese, "stop-request:stop-timeline")
	stopEN := timelineEventByID(t, english, "stop-request:stop-timeline")
	if stopZH.Title != "人工停止" || stopEN.Title != "Manual stop" {
		t.Fatalf("stop title = %q / %q", stopZH.Title, stopEN.Title)
	}
	if stopZH.Summary != "admin：上游维护窗口" {
		t.Fatalf("default stop summary changed: %q", stopZH.Summary)
	}
	if stopEN.Summary != "admin: 上游维护窗口" {
		t.Fatalf("english stop summary lost the raw reason: %q", stopEN.Summary)
	}

	recoveryZH := timelineEventByID(t, chinese, "recovery:recovery-timeline:accepted")
	recoveryEN := timelineEventByID(t, english, "recovery:recovery-timeline:accepted")
	if recoveryZH.Title != "恢复已受理" || recoveryEN.Title != "Recovery accepted" {
		t.Fatalf("recovery title = %q / %q", recoveryZH.Title, recoveryEN.Title)
	}
	if !strings.Contains(recoveryZH.Summary, "操作者=17") || !strings.Contains(recoveryZH.Summary, "重试外部暂时故障") {
		t.Fatalf("default recovery summary changed: %q", recoveryZH.Summary)
	}
	if !strings.Contains(recoveryEN.Summary, "Operator=17") || !strings.Contains(recoveryEN.Summary, "重试外部暂时故障") {
		t.Fatalf("english recovery summary lost the raw reason: %q", recoveryEN.Summary)
	}
}

func timelineEventByID(t *testing.T, events []TimelineEvent, eventID string) TimelineEvent {
	t.Helper()
	for _, event := range events {
		if event.EventID == eventID {
			return event
		}
	}
	t.Fatalf("missing timeline event %q in %#v", eventID, events)
	return TimelineEvent{}
}
