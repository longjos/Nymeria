package ics309

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/narvel/nymeria/internal/activity"
	"github.com/narvel/nymeria/internal/message"
)

func TestBuildFromMessages(t *testing.T) {
	now := time.Now()
	msgs := []message.Message{
		{ID: "1", From: "N0ABC", To: "N0XYZ", Body: "Status update", Inbound: true, Timestamp: now.Add(-3 * time.Minute)},
		{ID: "2", From: "N0XYZ", To: "N0ABC", Body: "Copy that", Inbound: false, Timestamp: now.Add(-2 * time.Minute)},
		{ID: "3", From: "N0DEF", To: "N0ABC", Body: "Welfare check", Inbound: true, Timestamp: now.Add(-1 * time.Minute)},
	}

	from := now.Add(-10 * time.Minute)
	to := now.Add(time.Minute)

	rows := BuildFromMessages(msgs, from, to, "")
	if len(rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(rows))
	}

	// Should be chronological order
	if rows[0].From != "N0ABC" {
		t.Errorf("row[0].From = %q, want N0ABC", rows[0].From)
	}
	if rows[1].From != "N0XYZ" {
		t.Errorf("row[1].From = %q, want N0XYZ", rows[1].From)
	}
	if rows[2].From != "N0DEF" {
		t.Errorf("row[2].From = %q, want N0DEF", rows[2].From)
	}

	// Verify subject extraction
	if rows[0].Subject != "Status update" {
		t.Errorf("row[0].Subject = %q, want 'Status update'", rows[0].Subject)
	}
}

func TestBuildFromMessages_TimeFilter(t *testing.T) {
	now := time.Now()
	msgs := []message.Message{
		{ID: "1", From: "N0ABC", To: "N0XYZ", Body: "Before range", Timestamp: now.Add(-10 * time.Minute)},
		{ID: "2", From: "N0ABC", To: "N0XYZ", Body: "In range", Timestamp: now.Add(-5 * time.Minute)},
		{ID: "3", From: "N0ABC", To: "N0XYZ", Body: "After range", Timestamp: now.Add(10 * time.Minute)},
	}

	from := now.Add(-7 * time.Minute)
	to := now

	rows := BuildFromMessages(msgs, from, to, "")
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rows))
	}
	if rows[0].Subject != "In range" {
		t.Errorf("row[0].Subject = %q, want 'In range'", rows[0].Subject)
	}
}

func TestBuildFromMessages_Empty(t *testing.T) {
	now := time.Now()
	rows := BuildFromMessages(nil, now.Add(-time.Hour), now, "")
	if len(rows) != 0 {
		t.Fatalf("expected 0 rows, got %d", len(rows))
	}

	rows = BuildFromMessages([]message.Message{}, now.Add(-time.Hour), now, "")
	if len(rows) != 0 {
		t.Fatalf("expected 0 rows for empty slice, got %d", len(rows))
	}
}

func TestBuildFromMessages_SourceFilter(t *testing.T) {
	now := time.Now()
	msgs := []message.Message{
		{ID: "1", From: "N0ABC", To: "N0XYZ", Body: "via RF", Timestamp: now},
	}

	from := now.Add(-time.Minute)
	to := now.Add(time.Minute)

	rows := BuildFromMessages(msgs, from, to, "RF")
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rows))
	}
	if rows[0].Method != "RF" {
		t.Errorf("row[0].Method = %q, want 'RF'", rows[0].Method)
	}
}

func TestExportCSV(t *testing.T) {
	now := time.Now()
	report := Report{
		Header: Header{
			IncidentName: "Spring Flood 2024",
			DateFrom:     now.Add(-2 * time.Hour),
			DateTo:       now,
			OperatorName: "John Doe",
			StationID:    "N0ABC",
		},
		Rows: []Row{
			{
				DateTime: now.Add(-90 * time.Minute),
				From:     "N0ABC",
				To:       "N0XYZ",
				Subject:  "Requesting status",
				Method:   "RF",
			},
			{
				DateTime: now.Add(-85 * time.Minute),
				From:     "N0XYZ",
				To:       "N0ABC",
				Subject:  "All clear sector 3",
				Method:   "RF",
			},
		},
	}

	var buf bytes.Buffer
	if err := ExportCSV(&buf, report); err != nil {
		t.Fatalf("ExportCSV error: %v", err)
	}

	csv := buf.String()

	// Check ICS-309 header row
	if !strings.Contains(csv, "ICS 309 Communications Log") {
		t.Error("CSV missing ICS 309 header")
	}
	if !strings.Contains(csv, "Spring Flood 2024") {
		t.Error("CSV missing incident name")
	}
	if !strings.Contains(csv, "N0ABC") {
		t.Error("CSV missing station ID")
	}
	if !strings.Contains(csv, "John Doe") {
		t.Error("CSV missing operator name")
	}

	// Check column headers
	if !strings.Contains(csv, "Date/Time") {
		t.Error("CSV missing Date/Time column")
	}
	if !strings.Contains(csv, "From") {
		t.Error("CSV missing From column")
	}
	if !strings.Contains(csv, "To") {
		t.Error("CSV missing To column")
	}
	if !strings.Contains(csv, "Subject") {
		t.Error("CSV missing Subject column")
	}
	if !strings.Contains(csv, "Method") {
		t.Error("CSV missing Method column")
	}

	// Check data rows
	if !strings.Contains(csv, "Requesting status") {
		t.Error("CSV missing first data row")
	}
	if !strings.Contains(csv, "All clear sector 3") {
		t.Error("CSV missing second data row")
	}
}

func TestBuildFromWxRelays(t *testing.T) {
	now := time.Now()

	mk := func(office, to, callsign, subject string, at time.Time) activity.Entry {
		d, _ := json.Marshal(WxRelayDetails{Office: office, To: to, Callsign: callsign, Subject: subject})
		return activity.Entry{
			Timestamp: at, Action: activity.ActionWxAlertRelayed, Details: string(d),
		}
	}

	entries := []activity.Entry{
		mk("KGRR", "Situation Board, BLN0, W1AW", "W8ABC", "Tornado Warning", now.Add(-2*time.Minute)),
		mk("", "Situation Board", "N0CALL", "Flood Watch", now.Add(-1*time.Minute)),
		// Wrong action — must be skipped.
		{Timestamp: now, Action: activity.ActionWxAlertReceived, Details: `{"office":"KGRR"}`},
		// Out of range — must be skipped.
		mk("KGRR", "BLN0", "W8ABC", "Severe Thunderstorm Warning", now.Add(-time.Hour)),
		// Malformed JSON — must be skipped, not crash.
		{Timestamp: now, Action: activity.ActionWxAlertRelayed, Details: "not json"},
	}

	from := now.Add(-10 * time.Minute)
	to := now

	rows := BuildFromWxRelays(entries, from, to)
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d: %+v", len(rows), rows)
	}

	// Chronological order.
	if rows[0].Subject != "Tornado Warning" || rows[1].Subject != "Flood Watch" {
		t.Errorf("rows not chronological: %+v", rows)
	}

	if rows[0].From != "NWS KGRR" {
		t.Errorf("From = %q, want %q", rows[0].From, "NWS KGRR")
	}
	if rows[0].To != "Situation Board, BLN0, W1AW" {
		t.Errorf("To = %q", rows[0].To)
	}
	if rows[0].Method != "NWS via Internet, relayed by W8ABC" {
		t.Errorf("Method = %q", rows[0].Method)
	}

	// Missing office falls back to plain "NWS".
	if rows[1].From != "NWS" {
		t.Errorf("From (no office) = %q, want %q", rows[1].From, "NWS")
	}
}

func TestExportCSV_Empty(t *testing.T) {
	report := Report{
		Header: Header{IncidentName: "Test"},
		Rows:   []Row{},
	}

	var buf bytes.Buffer
	if err := ExportCSV(&buf, report); err != nil {
		t.Fatalf("ExportCSV error: %v", err)
	}

	csv := buf.String()
	if !strings.Contains(csv, "ICS 309 Communications Log") {
		t.Error("CSV should still have headers for empty report")
	}
}

func TestBuildFromTailgateCalls(t *testing.T) {
	base := time.Date(2026, 12, 4, 14, 0, 0, 0, time.UTC)
	details := func(d TailgateCallDetails) string {
		b, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	maria := TailgateCallDetails{CallID: "b-9", By: "Maria Lopez", ByCallsign: "KD4VVC", RoleName: "REST 7", RoleNumber: "1027", DurationSec: 125}
	ken := TailgateCallDetails{CallID: "b-12", By: "Ken Ito", RoleName: "SAG 2", RoleNumber: "1012", DurationSec: 20}
	entries := []activity.Entry{
		{Timestamp: base.Add(10 * time.Minute), Action: activity.ActionTailgateCall, Details: details(ken)},
		{Timestamp: base.Add(5 * time.Minute), Action: activity.ActionTailgateCall, Details: details(maria)},
		{Timestamp: base.Add(6 * time.Minute), Action: activity.ActionWxAlertRelayed, Details: details(maria)}, // wrong action
		{Timestamp: base.Add(7 * time.Minute), Action: activity.ActionTailgateCall, Details: "not json"},       // skipped
		{Timestamp: base.Add(3 * time.Hour), Action: activity.ActionTailgateCall, Details: details(maria)},     // out of range
	}
	rows := BuildFromTailgateCalls(entries, base, base.Add(time.Hour))
	if len(rows) != 2 {
		t.Fatalf("rows = %+v, want 2", rows)
	}
	want := Row{DateTime: base.Add(5 * time.Minute), From: "Maria Lopez KD4VVC", To: "REST 7 1027",
		Subject: "Phone call via Tailgate, 2 min (Tailgate call b-9)", Method: "Tailgate phone"}
	if rows[0] != want {
		t.Errorf("row 0 = %+v, want %+v", rows[0], want)
	}
	if rows[1].From != "Ken Ito" || rows[1].To != "SAG 2 1012" || rows[1].Subject != "Phone call via Tailgate, under a minute (Tailgate call b-12)" {
		t.Errorf("row 1 = %+v", rows[1])
	}
}

func TestBuildFromTailgateCallsCallsignLogin(t *testing.T) {
	// A login name that is the call sign is not repeated.
	b, _ := json.Marshal(TailgateCallDetails{CallID: "b-3", By: "KD4VVC", ByCallsign: "KD4VVC", RoleName: "SAG 2", RoleNumber: "1012", DurationSec: 60})
	at := time.Date(2026, 12, 4, 14, 0, 0, 0, time.UTC)
	rows := BuildFromTailgateCalls([]activity.Entry{{Timestamp: at, Action: activity.ActionTailgateCall, Details: string(b)}}, at.Add(-time.Hour), at.Add(time.Hour))
	if len(rows) != 1 || rows[0].From != "KD4VVC" {
		t.Errorf("rows = %+v", rows)
	}
}

func TestTailgateCallDetailsJSON(t *testing.T) {
	b, _ := json.Marshal(TailgateCallDetails{CallID: "b-9"})
	for _, key := range []string{`"callId"`, `"by"`, `"byCallsign"`, `"roleName"`, `"roleNumber"`, `"durationSec"`} {
		if !strings.Contains(string(b), key) {
			t.Errorf("details JSON %s lacks %s", b, key)
		}
	}
	// Activity entries reach every role: no phone extension in them.
	if strings.Contains(string(b), `"from"`) {
		t.Errorf("details JSON %s carries the dialler's phone", b)
	}
}
