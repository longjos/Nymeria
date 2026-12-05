package annotation

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/narvel/nymeria/internal/object"
	"github.com/narvel/nymeria/internal/store"
)

// AnnotationType constants.
const (
	TypePoint = "point"
	TypeLine  = "line"
	TypeArea  = "area"
)

// Category constants.
const (
	CategoryIncident   = "incident"
	CategoryResource   = "resource"
	CategoryCheckpoint = "checkpoint"
	CategoryHazard     = "hazard"
	CategoryRoute      = "route"
	CategoryBoundary   = "boundary"
	CategoryAssignment = "assignment"
	CategoryGeneral    = "general"
	CategoryAid        = "aid"
	CategoryStaging    = "staging"
	CategoryShelter    = "shelter"
	CategoryParking    = "parking"
	CategoryStart      = "start"
	CategoryFinish     = "finish"
)

// Priority constants.
const (
	PriorityRoutine   = "routine"
	PriorityPriority  = "priority"
	PriorityUrgent    = "urgent"
	PriorityEmergency = "emergency"
)

// Event types.
const (
	EventAnnotationCreated       = "annotation_created"
	EventAnnotationUpdated       = "annotation_updated"
	EventAnnotationDeleted       = "annotation_deleted"
	EventAnnotationStatusChanged = "annotation_status_changed"

	// Aggregate (batch) events — one frame replaces N single-item frames.
	EventAnnotationsImported     = "annotations_imported"
	EventAnnotationsBatchDeleted = "annotations_batch_deleted"
	EventAnnotationsBatchUpdated = "annotations_batch_updated"
)

// maxBatchLabelRunes clamps a batch label to a sane display length.
const maxBatchLabelRunes = 120

// undoTTL is how long a bulk delete can be undone for.
const undoTTL = 60 * time.Second

// maxUndoEntries is how many bulk deletes are retained for undo.
const maxUndoEntries = 5

// ErrNoItems is returned when an import is asked to create nothing.
var ErrNoItems = errors.New("no items to import")

// ErrUndoExpired is returned when an undo token is unknown, consumed or stale.
var ErrUndoExpired = errors.New("undo window expired")

// ErrBatchNotFound is returned when a batch id matches no annotations.
type ErrBatchNotFound struct {
	ID     string
	Scoped bool
}

func (e *ErrBatchNotFound) Error() string {
	if e.Scoped {
		return fmt.Sprintf("batch %q not found in this scope", e.ID)
	}
	return fmt.Sprintf("batch %q not found", e.ID)
}

// ErrTransmittingMembers is returned when a delete would remove annotations
// that are live APRS objects and the caller did not request stopTransmit.
type ErrTransmittingMembers struct {
	IDs []string
}

func (e *ErrTransmittingMembers) Error() string {
	return fmt.Sprintf("%d annotations are transmitting as APRS objects", len(e.IDs))
}

// ErrKillFailed is returned when stopping an annotation's APRS object fails
// mid-delete; nothing further is removed.
type ErrKillFailed struct {
	AnnotationID string
	Err          error
}

func (e *ErrKillFailed) Error() string {
	return fmt.Sprintf("kill APRS object for annotation %q: %v", e.AnnotationID, e.Err)
}

func (e *ErrKillFailed) Unwrap() error { return e.Err }

// clampLabel trims a batch label to maxBatchLabelRunes runes.
func clampLabel(s string) string {
	r := []rune(s)
	if len(r) > maxBatchLabelRunes {
		return string(r[:maxBatchLabelRunes])
	}
	return s
}

// SequenceableCategories are the categories that may carry CheckpointMeta
// and therefore participate in route progress (internal/checkpoint) and
// course closure (internal/course).
var SequenceableCategories = map[string]bool{
	CategoryCheckpoint: true,
	CategoryAid:        true,
	CategoryStart:      true,
	CategoryFinish:     true,
}

// validCategories is the set of allowed category values.
var validCategories = map[string]bool{
	CategoryIncident:   true,
	CategoryResource:   true,
	CategoryCheckpoint: true,
	CategoryHazard:     true,
	CategoryRoute:      true,
	CategoryBoundary:   true,
	CategoryAssignment: true,
	CategoryGeneral:    true,
	CategoryAid:        true,
	CategoryStaging:    true,
	CategoryShelter:    true,
	CategoryParking:    true,
	CategoryStart:      true,
	CategoryFinish:     true,
}

// validPriorities is the set of allowed priority values.
var validPriorities = map[string]bool{
	PriorityRoutine:   true,
	PriorityPriority:  true,
	PriorityUrgent:    true,
	PriorityEmergency: true,
}

// categoryStatuses maps each category to its valid statuses.
var categoryStatuses = map[string]map[string]bool{
	CategoryIncident:   {"reported": true, "responding": true, "on-scene": true, "resolved": true, "escalated": true},
	CategoryResource:   {"planned": true, "open": true, "active": true, "at-capacity": true, "closing": true, "closed": true},
	CategoryCheckpoint: {"planned": true, "open": true, "active": true, "closed": true},
	CategoryHazard:     {"reported": true, "confirmed": true, "mitigated": true, "cleared": true},
	CategoryRoute:      {"planned": true, "active": true, "closed": true},
	CategoryBoundary:   {"planned": true, "active": true, "complete": true, "needs-re-search": true},
	CategoryAssignment: {"planned": true, "assigned": true, "in-progress": true, "complete": true, "incomplete": true},
	CategoryGeneral:    {"active": true, "resolved": true},
	CategoryAid:        {"planned": true, "active": true, "closed": true},
	CategoryStaging:    {"planned": true, "active": true, "closed": true},
	CategoryShelter:    {"planned": true, "active": true, "closed": true},
	CategoryParking:    {"planned": true, "active": true, "closed": true},
	CategoryStart:      {"planned": true, "active": true, "closed": true},
	CategoryFinish:     {"planned": true, "active": true, "closed": true},
}

// categoryGeometry maps each category to allowed geometry types.
var categoryGeometry = map[string]map[string]bool{
	CategoryIncident:   {TypePoint: true},
	CategoryResource:   {TypePoint: true},
	CategoryCheckpoint: {TypePoint: true},
	CategoryHazard:     {TypePoint: true, TypeArea: true},
	CategoryRoute:      {TypeLine: true},
	CategoryBoundary:   {TypeArea: true},
	CategoryAssignment: {TypePoint: true, TypeArea: true},
	CategoryGeneral:    {TypePoint: true, TypeLine: true, TypeArea: true},
	CategoryAid:        {TypePoint: true},
	CategoryStaging:    {TypePoint: true},
	CategoryShelter:    {TypePoint: true},
	CategoryParking:    {TypePoint: true},
	CategoryStart:      {TypePoint: true},
	CategoryFinish:     {TypePoint: true},
}

// terminalStatuses are statuses that auto-set ResolvedAt.
var terminalStatuses = map[string]bool{
	"resolved":  true,
	"closed":    true,
	"cleared":   true,
	"complete":  true,
	"escalated": true,
}

// defaultStatus returns the first valid status for a category.
var defaultStatus = map[string]string{
	CategoryIncident:   "reported",
	CategoryResource:   "active",
	CategoryCheckpoint: "planned",
	CategoryHazard:     "reported",
	CategoryRoute:      "planned",
	CategoryBoundary:   "planned",
	CategoryAssignment: "planned",
	CategoryGeneral:    "active",
	CategoryAid:        "planned",
	CategoryStaging:    "planned",
	CategoryShelter:    "planned",
	CategoryParking:    "planned",
	CategoryStart:      "planned",
	CategoryFinish:     "planned",
}

// Annotation represents a local map annotation.
type Annotation = store.Annotation

// Style represents annotation styling options.
type Style struct {
	Color       string  `json:"color,omitempty"`
	Opacity     float64 `json:"opacity,omitempty"`
	Weight      int     `json:"weight,omitempty"`
	FillColor   string  `json:"fillColor,omitempty"`
	FillOpacity float64 `json:"fillOpacity,omitempty"`
	Icon        string  `json:"icon,omitempty"`
}

// Event represents an annotation event for WebSocket broadcast.
type Event struct {
	Type string           `json:"type"`
	Data store.Annotation `json:"data"`
	// Batch, when non-nil, marks this as an aggregate event; the WebSocket
	// bridge broadcasts Batch instead of Data.
	Batch *BatchEvent `json:"-"`
}

// BatchEvent is the aggregate payload for import / bulk-delete / rename events.
type BatchEvent struct {
	BatchID     string             `json:"batchId,omitempty"`
	BatchLabel  string             `json:"batchLabel,omitempty"`
	NetID       string             `json:"netId,omitempty"`
	Count       int                `json:"count"`
	IDs         []string           `json:"ids,omitempty"`
	Annotations []store.Annotation `json:"annotations,omitempty"`
}

// BatchResult is the API envelope for a bulk create (import, copy, undo).
type BatchResult struct {
	BatchID     string             `json:"batchId"`
	BatchLabel  string             `json:"batchLabel"`
	NetID       string             `json:"netId,omitempty"`
	Count       int                `json:"count"`
	Annotations []store.Annotation `json:"annotations"`
}

// DeleteResult is the API envelope for a bulk delete.
type DeleteResult struct {
	BatchID              string     `json:"batchId,omitempty"`
	BatchLabel           string     `json:"batchLabel,omitempty"`
	Deleted              []string   `json:"deleted"`
	DeletedCount         int        `json:"deletedCount"`
	SkippedMissionLinked []string   `json:"skippedMissionLinked"`
	KilledObjects        int        `json:"killedObjects"`
	UndoToken            string     `json:"undoToken,omitempty"`
	UndoExpiresAt        *time.Time `json:"undoExpiresAt,omitempty"`
}

// undoEntry is a snapshot of one bulk delete, retained for undoTTL.
type undoEntry struct {
	token      string
	batchID    string
	batchLabel string
	netID      string
	anns       []store.Annotation
	metas      []store.CheckpointMeta
	deletedAt  time.Time
}

// Manager manages annotations with persistence and events.
type Manager struct {
	store        store.Store
	mu           sync.RWMutex
	annotations  map[string]Annotation
	operations   map[string]store.Operation
	events       chan Event
	syncing      map[string]bool // loop guard for mission↔annotation status sync
	objMgr       *object.Manager
	transmitting map[string]string // annID → objID

	beforeDelete func(store.Annotation)                          // cleanup hook (checkpoint meta)
	cpSnapshot   func(annotationID string) (store.CheckpointMeta, bool) // undo capture
	cpRestore    func(store.CheckpointMeta) (*store.CheckpointMeta, error)
	now          func() time.Time
	undoBuf      []undoEntry

	// statusGuard, when set, is consulted by ChangeStatus and by Update
	// (when Status changes) before persisting a status transition. An error
	// blocks the transition and nothing is saved or emitted. Registered by
	// internal/course to enforce "a rest stop may not close until sweep has
	// passed it". ChangeStatusUnguarded bypasses it for callers (course
	// itself) that have already enforced the same rule with full context.
	statusGuard func(a store.Annotation, newStatus string) error
}

// NewManager creates a new annotation Manager backed by the given store.
func NewManager(s store.Store) *Manager {
	return &Manager{
		store:        s,
		annotations:  make(map[string]Annotation),
		operations:   make(map[string]store.Operation),
		events:       make(chan Event, 256),
		syncing:      make(map[string]bool),
		transmitting: make(map[string]string),
		now:          time.Now,
	}
}

// SetBeforeDelete registers a cleanup hook invoked immediately before an
// annotation row is removed, on BOTH the single and batch delete paths.
func (m *Manager) SetBeforeDelete(fn func(store.Annotation)) {
	m.mu.Lock()
	m.beforeDelete = fn
	m.mu.Unlock()
}

// SetCheckpointSnapshot registers the read/write pair used to capture and
// restore checkpoint metadata across a bulk delete + undo.
func (m *Manager) SetCheckpointSnapshot(
	get func(annotationID string) (store.CheckpointMeta, bool),
	set func(store.CheckpointMeta) (*store.CheckpointMeta, error),
) {
	m.mu.Lock()
	m.cpSnapshot = get
	m.cpRestore = set
	m.mu.Unlock()
}

// SetStatusGuard registers the hook ChangeStatus and Update (on a Status
// change) consult before persisting. A nil guard (the default) means no
// behavior change. See the Manager.statusGuard field doc for the exact
// contract.
func (m *Manager) SetStatusGuard(fn func(a store.Annotation, newStatus string) error) {
	m.mu.Lock()
	m.statusGuard = fn
	m.mu.Unlock()
}

func (m *Manager) guard() func(a store.Annotation, newStatus string) error {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.statusGuard
}

// SetClock injects a time source (defaults to time.Now) so the undo TTL is
// testable without sleeping.
func (m *Manager) SetClock(now func() time.Time) {
	m.mu.Lock()
	m.now = now
	m.mu.Unlock()
}

func (m *Manager) clock() time.Time {
	m.mu.RLock()
	fn := m.now
	m.mu.RUnlock()
	if fn == nil {
		return time.Now()
	}
	return fn()
}

// Load loads annotations and operations from the store into the in-memory cache.
func (m *Manager) Load() error {
	loaded, err := m.store.LoadAnnotations()
	if err != nil {
		return fmt.Errorf("load annotations: %w", err)
	}

	ops, err := m.store.LoadOperations()
	if err != nil {
		return fmt.Errorf("load operations: %w", err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range loaded {
		m.annotations[a.ID] = a
	}
	for _, op := range ops {
		m.operations[op.ID] = op
	}
	return nil
}

// Create creates a new annotation, validates it, persists it, and emits an event.
func (m *Manager) Create(ann Annotation) (*Annotation, error) {
	created, err := m.createSilent(ann)
	if err != nil {
		return nil, err
	}
	m.emit(Event{Type: EventAnnotationCreated, Data: *created})
	return created, nil
}

// createSilent is Create minus the per-item event emission.
func (m *Manager) createSilent(ann Annotation) (*Annotation, error) {
	// Apply defaults for category/status/priority.
	if ann.Category == "" {
		ann.Category = CategoryGeneral
	}
	if ann.Status == "" {
		if ds, ok := defaultStatus[ann.Category]; ok {
			ann.Status = ds
		} else {
			ann.Status = "active"
		}
	}
	if ann.Priority == "" {
		ann.Priority = PriorityRoutine
	}

	if err := validate(ann); err != nil {
		return nil, err
	}

	ann.ID = uuid.New().String()
	now := time.Now().UTC()
	ann.CreatedAt = now
	ann.UpdatedAt = now

	if err := m.store.SaveAnnotation(ann); err != nil {
		return nil, fmt.Errorf("persist annotation: %w", err)
	}

	m.mu.Lock()
	m.annotations[ann.ID] = ann
	m.mu.Unlock()

	return &ann, nil
}

// restore re-inserts an annotation with its ORIGINAL id and timestamps.
func (m *Manager) restore(ann Annotation) error {
	if err := validate(ann); err != nil {
		return err
	}
	if err := m.store.SaveAnnotation(ann); err != nil {
		return fmt.Errorf("restore annotation: %w", err)
	}
	m.mu.Lock()
	m.annotations[ann.ID] = ann
	m.mu.Unlock()
	return nil
}

// Update updates an existing annotation, persists it, and emits an event.
func (m *Manager) Update(ann Annotation) (*Annotation, error) {
	m.mu.RLock()
	existing, exists := m.annotations[ann.ID]
	m.mu.RUnlock()

	if !exists {
		return nil, fmt.Errorf("annotation %q not found", ann.ID)
	}

	if err := validate(ann); err != nil {
		return nil, err
	}

	if ann.Status != existing.Status {
		if g := m.guard(); g != nil {
			if err := g(existing, ann.Status); err != nil {
				return nil, err
			}
		}
	}

	ann.CreatedAt = existing.CreatedAt
	ann.UpdatedAt = time.Now().UTC()

	if err := m.store.SaveAnnotation(ann); err != nil {
		return nil, fmt.Errorf("persist annotation: %w", err)
	}

	m.mu.Lock()
	m.annotations[ann.ID] = ann
	m.mu.Unlock()

	m.emit(Event{Type: EventAnnotationUpdated, Data: ann})

	return &ann, nil
}

// Delete removes an annotation, persists the change, and emits an event.
func (m *Manager) Delete(id string) error {
	m.mu.RLock()
	ann, exists := m.annotations[id]
	m.mu.RUnlock()

	if !exists {
		return fmt.Errorf("annotation %q not found", id)
	}

	m.runBeforeDelete(ann)

	if err := m.store.DeleteAnnotation(id); err != nil {
		return fmt.Errorf("delete annotation: %w", err)
	}

	m.mu.Lock()
	delete(m.annotations, id)
	m.mu.Unlock()

	m.emit(Event{Type: EventAnnotationDeleted, Data: ann})

	return nil
}

// All returns all annotations.
func (m *Manager) All() []Annotation {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]Annotation, 0, len(m.annotations))
	for _, a := range m.annotations {
		result = append(result, a)
	}
	return result
}

// AllForNet returns annotations for a specific net, sorted by SortOrder.
func (m *Manager) AllForNet(netID string) []Annotation {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var result []Annotation
	for _, a := range m.annotations {
		if a.NetID == netID {
			result = append(result, a)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].SortOrder < result[j].SortOrder
	})
	return result
}

// ReleaseNetAnnotations hands a net's annotations back to the shared,
// unscoped pool by clearing their NetID. Returns the annotations it released
// (empty, and no error, when the net owned none).
//
// This is what makes a course reusable. "Link existing" offers only
// annotations with no NetID, so without this a closed net kept its locations
// forever and every past event's rest stops became permanently unreachable —
// leaving Copy from, which duplicates rows, as the only way to run the same
// ride twice.
//
// It releases OWNERSHIP ONLY. Status, geometry, labels and sequence history
// are deliberately untouched: bulk-resolving a closed net's annotations
// stamped a ResolvedAt nobody earned and destroyed the record of what was
// still outstanding when the net ended (#117). Re-linking is the inverse, so
// unlike that, this is reversible.
func (m *Manager) ReleaseNetAnnotations(netID string) ([]Annotation, error) {
	if netID == "" {
		return nil, nil
	}

	m.mu.RLock()
	var targets []Annotation
	for _, a := range m.annotations {
		if a.NetID == netID {
			targets = append(targets, a)
		}
	}
	m.mu.RUnlock()

	sort.Slice(targets, func(i, j int) bool { return targets[i].SortOrder < targets[j].SortOrder })

	released := make([]Annotation, 0, len(targets))
	for _, a := range targets {
		a.NetID = ""
		a.UpdatedAt = time.Now().UTC()
		if err := m.store.SaveAnnotation(a); err != nil {
			// Partial release is safe to leave in place: every annotation
			// already written is simply unscoped, which is the goal. Report
			// the failure rather than rolling the rest back into the net.
			return released, fmt.Errorf("release annotation %q: %w", a.ID, err)
		}
		m.mu.Lock()
		m.annotations[a.ID] = a
		m.mu.Unlock()
		m.emit(Event{Type: EventAnnotationUpdated, Data: a})
		released = append(released, a)
	}
	return released, nil
}

// ImportItem represents a parsed GPX/KML waypoint or geometry for import.
type ImportItem struct {
	Name        string
	ShortName   string
	Description string
	Lat         float64
	Lon         float64
	Category    string
	ItemType    string // "point", "line", "area" — empty defaults to "point"
	GeometryJSON string // raw GeoJSON; if set, used directly instead of Lat/Lon
}

// ImportAnnotations bulk-creates annotations from parsed GPX/KML items, stamping
// every created row with a shared batch id and label. Passing a non-empty
// existingBatchID appends to that batch instead of minting a new one.
//
// The import is atomic: if any item fails, everything created so far is removed
// and no event is emitted.
func (m *Manager) ImportAnnotations(netID, sourceLabel, existingBatchID string, items []ImportItem) (BatchResult, error) {
	if len(items) == 0 {
		return BatchResult{}, ErrNoItems
	}

	batchID := existingBatchID
	batchLabel := clampLabel(sourceLabel)
	sortBase := 0

	if existingBatchID != "" {
		members := m.BatchMembers(existingBatchID)
		scoped := make([]Annotation, 0, len(members))
		for _, a := range members {
			if a.NetID == netID {
				scoped = append(scoped, a)
			}
		}
		if len(scoped) == 0 {
			return BatchResult{}, &ErrBatchNotFound{ID: existingBatchID, Scoped: true}
		}
		batchLabel = scoped[0].BatchLabel
		maxSort := -1
		for _, a := range m.AllForNet(netID) {
			if a.SortOrder > maxSort {
				maxSort = a.SortOrder
			}
		}
		sortBase = maxSort + 1
	} else {
		batchID = uuid.New().String()
	}

	created := make([]Annotation, 0, len(items))
	for i, item := range items {
		cat := item.Category
		if cat == "" {
			cat = CategoryGeneral
		}

		annType := item.ItemType
		if annType == "" {
			annType = TypePoint
		}

		geom := item.GeometryJSON
		if geom == "" {
			geom = fmt.Sprintf(`{"type":"Point","coordinates":[%f,%f]}`, item.Lon, item.Lat)
		}

		ann := Annotation{
			Type:        annType,
			Label:       item.Name,
			ShortName:   item.ShortName,
			Description: item.Description,
			Geometry:    geom,
			Category:    cat,
			NetID:       netID,
			SortOrder:   sortBase + i,
			BatchID:     batchID,
			BatchLabel:  batchLabel,
		}
		result, err := m.createSilent(ann)
		if err != nil {
			m.rollback(created)
			return BatchResult{}, fmt.Errorf("import item %q: %w", item.Name, err)
		}
		created = append(created, *result)
	}

	res := BatchResult{
		BatchID:     batchID,
		BatchLabel:  batchLabel,
		NetID:       netID,
		Count:       len(created),
		Annotations: created,
	}
	m.emitBatchCreated(res)
	return res, nil
}

// rollback removes annotations created during a failed bulk operation.
func (m *Manager) rollback(created []Annotation) {
	for _, a := range created {
		m.store.DeleteAnnotation(a.ID)
		m.mu.Lock()
		delete(m.annotations, a.ID)
		m.mu.Unlock()
	}
}

func (m *Manager) emitBatchCreated(res BatchResult) {
	m.emit(Event{Type: EventAnnotationsImported, Batch: &BatchEvent{
		BatchID:     res.BatchID,
		BatchLabel:  res.BatchLabel,
		NetID:       res.NetID,
		Count:       res.Count,
		Annotations: res.Annotations,
	}})
}

// CopyAnnotationsFromNet clones annotations from one net to another with new IDs,
// stamping the copies with a fresh batch id. sourceLabel is the source net's
// display name; the copy's batch label is "Copied from <sourceLabel>".
func (m *Manager) CopyAnnotationsFromNet(sourceNetID, targetNetID, sourceLabel string) (BatchResult, error) {
	source := m.AllForNet(sourceNetID)
	if len(source) == 0 {
		return BatchResult{}, ErrNoItems
	}

	if strings.TrimSpace(sourceLabel) == "" {
		sourceLabel = "another net"
	}
	batchID := uuid.New().String()
	batchLabel := clampLabel("Copied from " + sourceLabel)

	created := make([]Annotation, 0, len(source))
	for _, a := range source {
		ann := Annotation{
			Type:        a.Type,
			Label:       a.Label,
			ShortName:   a.ShortName,
			Description: a.Description,
			Geometry:    a.Geometry,
			Style:       a.Style,
			Category:    a.Category,
			Priority:    a.Priority,
			NetID:       targetNetID,
			SortOrder:   a.SortOrder,
			BatchID:     batchID,
			BatchLabel:  batchLabel,
		}
		result, err := m.createSilent(ann)
		if err != nil {
			m.rollback(created)
			return BatchResult{}, fmt.Errorf("copy annotation %q: %w", a.Label, err)
		}
		created = append(created, *result)
	}

	res := BatchResult{
		BatchID:     batchID,
		BatchLabel:  batchLabel,
		NetID:       targetNetID,
		Count:       len(created),
		Annotations: created,
	}
	m.emitBatchCreated(res)
	return res, nil
}

// BatchMembers returns every annotation carrying the given batch id, ordered by
// SortOrder.
func (m *Manager) BatchMembers(batchID string) []Annotation {
	if batchID == "" {
		return nil
	}

	m.mu.RLock()
	var result []Annotation
	for _, a := range m.annotations {
		if a.BatchID == batchID {
			result = append(result, a)
		}
	}
	m.mu.RUnlock()

	sort.Slice(result, func(i, j int) bool {
		if result[i].SortOrder != result[j].SortOrder {
			return result[i].SortOrder < result[j].SortOrder
		}
		return result[i].ID < result[j].ID
	})
	return result
}

// TransmittingIn returns the subset of ids that are live APRS objects.
func (m *Manager) TransmittingIn(ids []string) []string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var out []string
	for _, id := range ids {
		if _, ok := m.transmitting[id]; ok {
			out = append(out, id)
		}
	}
	return out
}

// DeleteBatch removes every annotation in a batch.
func (m *Manager) DeleteBatch(batchID string, includeMissionLinked, stopTransmit bool) (DeleteResult, error) {
	members := m.BatchMembers(batchID)
	if len(members) == 0 {
		return DeleteResult{}, &ErrBatchNotFound{ID: batchID}
	}
	return m.deleteSet(members, includeMissionLinked, stopTransmit)
}

// DeleteMany removes the given annotations by id, skipping ids that no longer exist.
func (m *Manager) DeleteMany(ids []string, includeMissionLinked, stopTransmit bool) (DeleteResult, error) {
	if len(ids) == 0 {
		return DeleteResult{}, fmt.Errorf("no annotation ids provided")
	}

	seen := make(map[string]bool, len(ids))
	var members []Annotation
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if a, ok := m.Get(id); ok {
			members = append(members, *a)
		}
	}
	return m.deleteSet(members, includeMissionLinked, stopTransmit)
}

// deleteSet is the shared removal path for DeleteBatch and DeleteMany.
func (m *Manager) deleteSet(anns []Annotation, includeMissionLinked, stopTransmit bool) (DeleteResult, error) {
	res := DeleteResult{
		Deleted:              []string{},
		SkippedMissionLinked: []string{},
	}
	if len(anns) == 0 {
		return res, nil
	}

	// Batch identity: only when every member shares one non-empty batch.
	batchID := anns[0].BatchID
	batchLabel := anns[0].BatchLabel
	netID := anns[0].NetID
	for _, a := range anns {
		if a.BatchID != batchID {
			batchID, batchLabel = "", ""
			break
		}
	}
	res.BatchID = batchID
	res.BatchLabel = batchLabel

	// 1. Candidates after the mission-link filter.
	var candidates []Annotation
	for _, a := range anns {
		if len(a.MissionIDs) > 0 && !includeMissionLinked {
			res.SkippedMissionLinked = append(res.SkippedMissionLinked, a.ID)
			continue
		}
		candidates = append(candidates, a)
	}

	candidateIDs := make([]string, 0, len(candidates))
	for _, a := range candidates {
		candidateIDs = append(candidateIDs, a.ID)
	}
	if tx := m.TransmittingIn(candidateIDs); len(tx) > 0 && !stopTransmit {
		return DeleteResult{}, &ErrTransmittingMembers{IDs: tx}
	}

	// 2. Kill every live APRS object FIRST. A kill failure aborts the whole
	// delete before any row is removed, so a failure can never leave a
	// silently half-deleted set (objects already killed simply stop
	// beaconing; their annotations survive and can be re-promoted).
	for _, a := range candidates {
		if m.IsTransmitting(a.ID) {
			if err := m.StopTransmitting(a.ID); err != nil {
				return DeleteResult{}, &ErrKillFailed{AnnotationID: a.ID, Err: err}
			}
			res.KilledObjects++
		}
	}

	// 3. Remove the rows. A store failure rolls back everything removed in
	// this call so the result is all-or-nothing.
	var snapshot []Annotation
	var metas []store.CheckpointMeta

	for _, a := range candidates {
		if meta, ok := m.snapshotCheckpointMeta(a.ID); ok {
			metas = append(metas, meta)
		}

		m.runBeforeDelete(a)

		if err := m.store.DeleteAnnotation(a.ID); err != nil {
			m.rollbackDeleted(snapshot, metas)
			return DeleteResult{}, fmt.Errorf("delete annotation %q: %w", a.ID, err)
		}
		m.mu.Lock()
		delete(m.annotations, a.ID)
		m.mu.Unlock()

		snapshot = append(snapshot, a)
		res.Deleted = append(res.Deleted, a.ID)
	}
	res.DeletedCount = len(res.Deleted)

	if res.DeletedCount > 0 {
		deletedAt := m.clock()
		token := uuid.New().String()
		expires := deletedAt.Add(undoTTL)
		m.pushUndo(undoEntry{
			token:      token,
			batchID:    batchID,
			batchLabel: batchLabel,
			netID:      netID,
			anns:       snapshot,
			metas:      metas,
			deletedAt:  deletedAt,
		})
		res.UndoToken = token
		res.UndoExpiresAt = &expires

		m.emit(Event{Type: EventAnnotationsBatchDeleted, Batch: &BatchEvent{
			BatchID:    batchID,
			BatchLabel: batchLabel,
			NetID:      netID,
			Count:      res.DeletedCount,
			IDs:        res.Deleted,
		}})
	}

	return res, nil
}

// rollbackDeleted restores annotations (and their checkpoint metadata) removed
// earlier in a failed deleteSet run, keeping a bulk delete all-or-nothing.
func (m *Manager) rollbackDeleted(anns []Annotation, metas []store.CheckpointMeta) {
	for _, a := range anns {
		if err := m.restore(a); err != nil {
			log.Printf("[annotation] rollback restore %s: %v", a.ID, err)
		}
	}

	m.mu.RLock()
	cpRestore := m.cpRestore
	m.mu.RUnlock()
	if cpRestore == nil {
		return
	}
	for _, meta := range metas {
		if _, err := cpRestore(meta); err != nil {
			log.Printf("[annotation] rollback checkpoint meta: %v", err)
		}
	}
}

func (m *Manager) runBeforeDelete(a Annotation) {
	m.mu.RLock()
	fn := m.beforeDelete
	m.mu.RUnlock()
	if fn != nil {
		fn(a)
	}
}

func (m *Manager) snapshotCheckpointMeta(id string) (store.CheckpointMeta, bool) {
	m.mu.RLock()
	fn := m.cpSnapshot
	m.mu.RUnlock()
	if fn == nil {
		return store.CheckpointMeta{}, false
	}
	return fn(id)
}

// pushUndo appends an undo entry, evicting expired entries and the oldest
// beyond maxUndoEntries.
func (m *Manager) pushUndo(e undoEntry) {
	now := m.clock()

	m.mu.Lock()
	defer m.mu.Unlock()

	kept := m.undoBuf[:0:0]
	for _, existing := range m.undoBuf {
		if now.Sub(existing.deletedAt) <= undoTTL {
			kept = append(kept, existing)
		}
	}
	kept = append(kept, e)
	if len(kept) > maxUndoEntries {
		kept = kept[len(kept)-maxUndoEntries:]
	}
	m.undoBuf = kept
}

// UndoDelete restores a bulk delete within the undo window.
func (m *Manager) UndoDelete(token string) (BatchResult, error) {
	now := m.clock()

	m.mu.Lock()
	var entry *undoEntry
	kept := m.undoBuf[:0:0]
	for _, e := range m.undoBuf {
		if now.Sub(e.deletedAt) > undoTTL {
			continue
		}
		if e.token == token && entry == nil {
			found := e
			entry = &found
			continue // consume
		}
		kept = append(kept, e)
	}
	m.undoBuf = kept
	m.mu.Unlock()

	if entry == nil {
		return BatchResult{}, ErrUndoExpired
	}

	restored := make([]Annotation, 0, len(entry.anns))
	for _, a := range entry.anns {
		if err := m.restore(a); err != nil {
			return BatchResult{}, fmt.Errorf("restore annotation %q: %w", a.ID, err)
		}
		restored = append(restored, a)
	}

	m.mu.RLock()
	cpRestore := m.cpRestore
	m.mu.RUnlock()
	if cpRestore != nil {
		for _, meta := range entry.metas {
			cpRestore(meta)
		}
	}

	res := BatchResult{
		BatchID:     entry.batchID,
		BatchLabel:  entry.batchLabel,
		NetID:       entry.netID,
		Count:       len(restored),
		Annotations: restored,
	}
	m.emitBatchCreated(res)
	return res, nil
}

// RenameBatch renames every annotation in a batch and returns the row count.
func (m *Manager) RenameBatch(batchID, label string) (int, error) {
	label = clampLabel(strings.TrimSpace(label))
	if label == "" {
		return 0, fmt.Errorf("batch label is required")
	}

	members := m.BatchMembers(batchID)
	if len(members) == 0 {
		return 0, &ErrBatchNotFound{ID: batchID}
	}

	now := time.Now().UTC()
	n, err := m.store.UpdateAnnotationBatchLabel(batchID, label, now)
	if err != nil {
		return 0, fmt.Errorf("rename batch: %w", err)
	}

	m.mu.Lock()
	for id, a := range m.annotations {
		if a.BatchID == batchID {
			a.BatchLabel = label
			a.UpdatedAt = now
			m.annotations[id] = a
		}
	}
	m.mu.Unlock()

	if n == 0 {
		n = len(members)
	}

	m.emit(Event{Type: EventAnnotationsBatchUpdated, Batch: &BatchEvent{
		BatchID:    batchID,
		BatchLabel: label,
		Count:      n,
	}})

	return n, nil
}

// AllFiltered returns annotations matching the given filter from the in-memory cache.
func (m *Manager) AllFiltered(filter store.AnnotationFilter) []Annotation {
	m.mu.RLock()
	defer m.mu.RUnlock()

	now := time.Now()
	result := make([]Annotation, 0)
	for _, a := range m.annotations {
		if filter.Category != "" && a.Category != filter.Category {
			continue
		}
		if filter.Status != "" && a.Status != filter.Status {
			continue
		}
		if filter.Priority != "" && a.Priority != filter.Priority {
			continue
		}
		if filter.OperationID != "" && a.OperationID != filter.OperationID {
			continue
		}
		if filter.BatchID != "" && a.BatchID != filter.BatchID {
			continue
		}
		if !filter.IncludeExpired && a.ExpiresAt != nil && a.ExpiresAt.Before(now) {
			continue
		}
		result = append(result, a)
	}
	return result
}

// Get returns an annotation by ID.
func (m *Manager) Get(id string) (*Annotation, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	a, ok := m.annotations[id]
	if !ok {
		return nil, false
	}
	return &a, true
}

// ChangeStatus changes an annotation's status, validates it, checks the
// registered status guard (if any), and emits an event.
func (m *Manager) ChangeStatus(id, newStatus string) (*Annotation, error) {
	return m.changeStatus(id, newStatus, true)
}

// ChangeStatusUnguarded is ChangeStatus without consulting the registered
// status guard. Used by internal/course after it has already enforced the
// same rule itself with full context (e.g. an explicit NCS override).
func (m *Manager) ChangeStatusUnguarded(id, newStatus string) (*Annotation, error) {
	return m.changeStatus(id, newStatus, false)
}

func (m *Manager) changeStatus(id, newStatus string, checkGuard bool) (*Annotation, error) {
	m.mu.RLock()
	ann, exists := m.annotations[id]
	m.mu.RUnlock()

	if !exists {
		return nil, fmt.Errorf("annotation %q not found", id)
	}

	if err := ValidateStatusForCategory(ann.Category, newStatus); err != nil {
		return nil, err
	}

	if checkGuard {
		if g := m.guard(); g != nil {
			if err := g(ann, newStatus); err != nil {
				return nil, err
			}
		}
	}

	ann.Status = newStatus
	ann.UpdatedAt = time.Now().UTC()

	// Auto-set ResolvedAt on terminal statuses.
	if terminalStatuses[newStatus] && ann.ResolvedAt == nil {
		now := time.Now().UTC()
		ann.ResolvedAt = &now
	}

	if err := m.store.SaveAnnotation(ann); err != nil {
		return nil, fmt.Errorf("persist annotation: %w", err)
	}

	m.mu.Lock()
	m.annotations[id] = ann
	m.mu.Unlock()

	m.emit(Event{Type: EventAnnotationStatusChanged, Data: ann})

	return &ann, nil
}

// GetByMissionID returns the first annotation linked to a mission.
func (m *Manager) GetByMissionID(missionID string) (*Annotation, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for _, a := range m.annotations {
		for _, mid := range a.MissionIDs {
			if mid == missionID {
				return &a, true
			}
		}
	}
	return nil, false
}

// GetAllByMissionID returns all annotations linked to a mission.
func (m *Manager) GetAllByMissionID(missionID string) []Annotation {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var result []Annotation
	for _, a := range m.annotations {
		for _, mid := range a.MissionIDs {
			if mid == missionID {
				result = append(result, a)
				break
			}
		}
	}
	return result
}

// AddMissionLink adds a mission ID to an annotation's MissionIDs (rejects duplicates).
func (m *Manager) AddMissionLink(id, missionID string) (*Annotation, error) {
	m.mu.RLock()
	ann, exists := m.annotations[id]
	m.mu.RUnlock()

	if !exists {
		return nil, fmt.Errorf("annotation %q not found", id)
	}

	for _, mid := range ann.MissionIDs {
		if mid == missionID {
			return nil, fmt.Errorf("annotation already linked to mission %q", missionID)
		}
	}

	ann.MissionIDs = append(ann.MissionIDs, missionID)
	ann.UpdatedAt = time.Now().UTC()

	if err := m.store.SaveAnnotation(ann); err != nil {
		return nil, fmt.Errorf("persist annotation: %w", err)
	}

	m.mu.Lock()
	m.annotations[id] = ann
	m.mu.Unlock()

	m.emit(Event{Type: EventAnnotationUpdated, Data: ann})
	return &ann, nil
}

// RemoveMissionLink removes a specific mission ID from an annotation's MissionIDs.
func (m *Manager) RemoveMissionLink(id, missionID string) (*Annotation, error) {
	m.mu.RLock()
	ann, exists := m.annotations[id]
	m.mu.RUnlock()

	if !exists {
		return nil, fmt.Errorf("annotation %q not found", id)
	}

	newIDs := make([]string, 0, len(ann.MissionIDs))
	removed := false
	for _, mid := range ann.MissionIDs {
		if mid == missionID {
			removed = true
		} else {
			newIDs = append(newIDs, mid)
		}
	}
	if !removed {
		return nil, fmt.Errorf("annotation not linked to mission %q", missionID)
	}

	ann.MissionIDs = newIDs
	ann.UpdatedAt = time.Now().UTC()

	if err := m.store.SaveAnnotation(ann); err != nil {
		return nil, fmt.Errorf("persist annotation: %w", err)
	}

	m.mu.Lock()
	m.annotations[id] = ann
	m.mu.Unlock()

	m.emit(Event{Type: EventAnnotationUpdated, Data: ann})
	return &ann, nil
}

// CreateFromMission creates an annotation from a net mission's location data.
func (m *Manager) CreateFromMission(mission store.NetMission, createdBy, createdByName string) (*Annotation, error) {
	if mission.Lat == nil || mission.Lon == nil {
		return nil, fmt.Errorf("mission has no location")
	}

	geom := fmt.Sprintf(`{"type":"Point","coordinates":[%f,%f]}`, *mission.Lon, *mission.Lat)

	return m.Create(Annotation{
		Type:          TypePoint,
		Label:         mission.Title,
		Description:   mission.Description,
		Geometry:      geom,
		Category:      CategoryAssignment,
		Priority:      mission.Priority,
		MissionIDs:    []string{mission.ID},
		CreatedBy:     createdBy,
		CreatedByName: createdByName,
	})
}

// missionToAnnotationStatus maps net mission status to annotation status.
var missionToAnnotationStatus = map[string]string{
	"open":      "planned",
	"active":    "in-progress",
	"complete":  "complete",
	"cancelled": "incomplete",
}

// annotationToMissionStatus maps annotation status to net mission status.
var annotationToMissionStatus = map[string]string{
	"planned":     "open",
	"assigned":    "active",
	"in-progress": "active",
	"complete":    "complete",
	"incomplete":  "cancelled", // stood down, not done (missions review M14)
	"resolved":    "complete",
	"closed":      "complete",
	"cleared":     "complete",
}

// SyncStatusFromMission updates an annotation's status when its linked mission changes.
func (m *Manager) SyncStatusFromMission(missionID, missionStatus string) error {
	m.mu.RLock()
	syncing := m.syncing[missionID]
	m.mu.RUnlock()
	if syncing {
		return nil // loop guard
	}

	ann, found := m.GetByMissionID(missionID)
	if !found {
		return nil
	}

	newStatus, ok := missionToAnnotationStatus[missionStatus]
	if !ok {
		return nil
	}
	if ann.Status == newStatus {
		return nil
	}

	// Verify the status is valid for this category.
	if err := ValidateStatusForCategory(ann.Category, newStatus); err != nil {
		return nil // silently skip if invalid
	}

	m.mu.Lock()
	m.syncing[missionID] = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.syncing, missionID)
		m.mu.Unlock()
	}()

	_, err := m.ChangeStatus(ann.ID, newStatus)
	return err
}

// SyncStatusToMission returns the mapped mission status for an annotation's current status.
// Returns all linked mission IDs and the mapped status.
func (m *Manager) SyncStatusToMission(annID string) (missionIDs []string, missionStatus string, err error) {
	ann, found := m.Get(annID)
	if !found {
		return nil, "", fmt.Errorf("annotation %q not found", annID)
	}
	if len(ann.MissionIDs) == 0 {
		return nil, "", fmt.Errorf("annotation has no linked mission")
	}

	mapped, ok := annotationToMissionStatus[ann.Status]
	if !ok {
		mapped = "open"
	}
	return ann.MissionIDs, mapped, nil
}

// ClearMissionLink removes all mission links from an annotation.
func (m *Manager) ClearMissionLink(id string) (*Annotation, error) {
	m.mu.RLock()
	ann, exists := m.annotations[id]
	m.mu.RUnlock()

	if !exists {
		return nil, fmt.Errorf("annotation %q not found", id)
	}

	ann.MissionIDs = nil
	ann.UpdatedAt = time.Now().UTC()

	if err := m.store.SaveAnnotation(ann); err != nil {
		return nil, fmt.Errorf("persist annotation: %w", err)
	}

	m.mu.Lock()
	m.annotations[id] = ann
	m.mu.Unlock()

	m.emit(Event{Type: EventAnnotationUpdated, Data: ann})
	return &ann, nil
}

// --- Operation management ---

// CreateOperation creates a new operation.
func (m *Manager) CreateOperation(op store.Operation) (*store.Operation, error) {
	if strings.TrimSpace(op.Name) == "" {
		return nil, fmt.Errorf("operation name is required")
	}

	op.ID = uuid.New().String()
	now := time.Now().UTC()
	op.CreatedAt = now
	if op.Status == "" {
		op.Status = "active"
	}

	if err := m.store.SaveOperation(op); err != nil {
		return nil, fmt.Errorf("persist operation: %w", err)
	}

	m.mu.Lock()
	m.operations[op.ID] = op
	m.mu.Unlock()

	return &op, nil
}

// AllOperations returns all operations.
func (m *Manager) AllOperations() []store.Operation {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]store.Operation, 0, len(m.operations))
	for _, op := range m.operations {
		result = append(result, op)
	}
	return result
}

// GetOperation returns an operation by ID.
func (m *Manager) GetOperation(id string) (*store.Operation, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	op, ok := m.operations[id]
	if !ok {
		return nil, false
	}
	return &op, true
}

// ArchiveOperation archives an operation and expires all linked annotations.
func (m *Manager) ArchiveOperation(id string) error {
	m.mu.RLock()
	op, ok := m.operations[id]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("operation %q not found", id)
	}

	now := time.Now().UTC()
	op.Status = "archived"
	op.ArchivedAt = &now

	if err := m.store.SaveOperation(op); err != nil {
		return fmt.Errorf("persist operation: %w", err)
	}

	m.mu.Lock()
	m.operations[id] = op

	// Expire all annotations linked to this operation.
	for annID, ann := range m.annotations {
		if ann.OperationID == id && ann.ExpiresAt == nil {
			ann.ExpiresAt = &now
			m.annotations[annID] = ann
			m.store.SaveAnnotation(ann)
		}
	}
	m.mu.Unlock()

	return nil
}

// --- APRS Object Bridge ---

// SetObjectManager sets the object manager for APRS object bridging.
func (m *Manager) SetObjectManager(om *object.Manager) {
	m.objMgr = om
}

// geojsonPoint is used for extracting coordinates from GeoJSON Point geometry.
type geojsonPoint struct {
	Type        string    `json:"type"`
	Coordinates []float64 `json:"coordinates"`
}

// PromoteToObject transmits an annotation as an APRS Object.
func (m *Manager) PromoteToObject(id string) (*Annotation, error) {
	if m.objMgr == nil {
		return nil, fmt.Errorf("object manager not available")
	}

	m.mu.RLock()
	ann, exists := m.annotations[id]
	_, alreadyTx := m.transmitting[id]
	m.mu.RUnlock()

	if !exists {
		return nil, fmt.Errorf("annotation %q not found", id)
	}
	if alreadyTx {
		return nil, fmt.Errorf("annotation is already being transmitted")
	}
	if ann.Type != TypePoint {
		return nil, fmt.Errorf("only point annotations can be transmitted as APRS objects")
	}

	// Extract lat/lon from GeoJSON.
	var pt geojsonPoint
	if err := json.Unmarshal([]byte(ann.Geometry), &pt); err != nil || len(pt.Coordinates) < 2 {
		return nil, fmt.Errorf("cannot extract coordinates from geometry")
	}
	lon, lat := pt.Coordinates[0], pt.Coordinates[1]

	// Truncate label to 9 chars for APRS Object name.
	name := ann.Label
	if len(name) > 9 {
		name = name[:9]
	}

	sym := SymbolForCategory(ann.Category)

	obj, err := m.objMgr.CreateObject(object.Object{
		Name:    name,
		Lat:     lat,
		Lon:     lon,
		Symbol:  sym,
		Comment: ann.Description,
		Live:    true,
	})
	if err != nil {
		return nil, fmt.Errorf("create APRS object: %w", err)
	}

	m.mu.Lock()
	m.transmitting[id] = obj.ID
	m.mu.Unlock()

	return &ann, nil
}

// StopTransmitting kills the APRS Object for an annotation.
func (m *Manager) StopTransmitting(id string) error {
	if m.objMgr == nil {
		return fmt.Errorf("object manager not available")
	}

	m.mu.RLock()
	objID, ok := m.transmitting[id]
	m.mu.RUnlock()

	if !ok {
		return fmt.Errorf("annotation %q is not being transmitted", id)
	}

	if err := m.objMgr.KillObject(objID); err != nil {
		return fmt.Errorf("kill APRS object: %w", err)
	}

	m.mu.Lock()
	delete(m.transmitting, id)
	m.mu.Unlock()

	return nil
}

// IsTransmitting returns whether an annotation is currently being transmitted.
func (m *Manager) IsTransmitting(id string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.transmitting[id]
	return ok
}

// Events returns the events channel for WebSocket broadcast.
func (m *Manager) Events() <-chan Event {
	return m.events
}

func (m *Manager) emit(evt Event) {
	select {
	case m.events <- evt:
	default:
	}
}

// --- Validation ---

// ValidateCategory checks that the category is valid.
func ValidateCategory(cat string) error {
	if !validCategories[cat] {
		return fmt.Errorf("unknown category: %q", cat)
	}
	return nil
}

// ValidatePriority checks that the priority is valid.
func ValidatePriority(pri string) error {
	if !validPriorities[pri] {
		return fmt.Errorf("unknown priority: %q", pri)
	}
	return nil
}

// ValidateStatusForCategory checks that the status is valid for the given category.
func ValidateStatusForCategory(cat, status string) error {
	statuses, ok := categoryStatuses[cat]
	if !ok {
		return fmt.Errorf("unknown category: %q", cat)
	}
	if !statuses[status] {
		return fmt.Errorf("status %q is not valid for category %q", status, cat)
	}
	return nil
}

// ValidateCategoryGeometry checks that the geometry type is valid for the category.
func ValidateCategoryGeometry(cat, geomType string) error {
	allowed, ok := categoryGeometry[cat]
	if !ok {
		return fmt.Errorf("unknown category: %q", cat)
	}
	if !allowed[geomType] {
		return fmt.Errorf("geometry type %q is not valid for category %q", geomType, cat)
	}
	return nil
}

// geojsonGeometry is used for validating GeoJSON geometry type.
type geojsonGeometry struct {
	Type string `json:"type"`
}

// expectedGeometryType maps annotation types to GeoJSON geometry types.
var expectedGeometryType = map[string]string{
	TypePoint: "Point",
	TypeLine:  "LineString",
	TypeArea:  "Polygon",
}

// validate checks that the annotation has a valid type, non-empty label,
// and valid GeoJSON geometry matching the annotation type.
func validate(ann Annotation) error {
	if strings.TrimSpace(ann.Label) == "" {
		return fmt.Errorf("label is required")
	}

	if strings.TrimSpace(ann.Geometry) == "" {
		return fmt.Errorf("geometry is required")
	}

	expected, ok := expectedGeometryType[ann.Type]
	if !ok {
		return fmt.Errorf("unknown annotation type: %q", ann.Type)
	}

	var g geojsonGeometry
	if err := json.Unmarshal([]byte(ann.Geometry), &g); err != nil {
		return fmt.Errorf("invalid geometry JSON: %w", err)
	}

	if g.Type != expected {
		return fmt.Errorf("geometry type %q does not match annotation type %q (expected %q)", g.Type, ann.Type, expected)
	}

	// Validate category-geometry compatibility when category is set and not general.
	if ann.Category != "" && ann.Category != CategoryGeneral {
		if err := ValidateCategoryGeometry(ann.Category, ann.Type); err != nil {
			return err
		}
	}

	return nil
}
