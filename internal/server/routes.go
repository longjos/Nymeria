package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/narvel/nymeria/internal/activity"
	"github.com/narvel/nymeria/internal/annotation"
	"github.com/narvel/nymeria/internal/aprs"
	"github.com/narvel/nymeria/internal/checkpoint"
	"github.com/narvel/nymeria/internal/course"
	"github.com/narvel/nymeria/internal/ics309"
	"github.com/narvel/nymeria/internal/message"
	"github.com/narvel/nymeria/internal/netcontrol"
	"github.com/narvel/nymeria/internal/object"
	"github.com/narvel/nymeria/internal/server/ws"
	"github.com/narvel/nymeria/internal/session"
	"github.com/narvel/nymeria/internal/station"
	"github.com/narvel/nymeria/internal/store"
	"github.com/narvel/nymeria/internal/tilecache"
)

func (s *Server) routes() {
	s.router.Route("/api", func(r chi.Router) {
		// Public endpoints — no auth required
		r.Get("/health", s.handleHealth)
		r.Get("/config", s.handleGetConfig)
		r.Post("/setup", s.handleSetup)
		r.Post("/session", s.handleLogin)

		// Read-only endpoints — observers and above
		r.Group(func(r chi.Router) {
			r.Use(RequireRole(session.RoleObserver))
			r.Get("/stations", s.handleGetStations)
			r.Get("/stations/{callsign}", s.handleGetStation)
			r.Get("/bulletins", s.handleGetBulletins)
			r.Get("/messages", s.handleGetMessages)
			r.Get("/messages/{callsign}", s.handleGetMessagesForCallsign)
			r.Post("/messages/{callsign}/read", s.handleMarkConversationRead)
			r.Get("/transports", s.handleGetTransports)
			r.Get("/gps", s.handleGetGPS)
			r.Get("/objects", s.handleGetObjects)
			r.Get("/items", s.handleGetItems)
			r.Get("/annotations", s.handleGetAnnotations)
			r.Get("/annotation-templates", s.handleGetAnnotationTemplates)
			r.Get("/operations", s.handleGetOperations)
			r.Get("/operations/{id}", s.handleGetOperation)
			r.Get("/activity", s.handleGetActivity)
			r.Get("/tailgate/state", s.handleGetTailgateState)
			r.Get("/activity/export", s.handleExportActivityCSV)

			// Weather
			r.Get("/weather/stations", s.handleGetWeatherStations)
			r.Get("/weather/config", s.handleGetWeatherConfig)
			r.Get("/weather/{callsign}", s.handleGetWeatherReadings)

			// Telemetry
			r.Get("/telemetry/stations", s.handleGetTelemetryStations)
			r.Get("/telemetry/{callsign}", s.handleGetTelemetryReadings)

			// ICS-309 Communications Log
			r.Get("/ics309", s.handleGetICS309)
			r.Get("/ics309/export", s.handleExportICS309CSV)

			// Tile cache — status (observer+)
			r.Get("/tiles/cache", s.handleTileCacheStatus)

			// Session management — requires a valid session
			r.Get("/session", s.handleGetSession)
			r.Delete("/session", s.handleLogout)
			r.Get("/users", s.handleGetUsers)

			// Tactical aliases — read access for observers
			r.Get("/tactical", s.handleGetTacticalAliases)
		})

		// Plotter endpoints — annotations + tactical aliases write access
		r.Group(func(r chi.Router) {
			r.Use(RequireRole(session.RolePlotter))
			r.Post("/annotations", s.handleCreateAnnotation)
			r.Put("/annotations/{id}", s.handleUpdateAnnotation)
			r.Delete("/annotations/{id}", s.handleDeleteAnnotation)
			r.Post("/annotations/import", s.handleImportAnnotations)
			r.Post("/annotations/bulk-delete", s.handleBulkDeleteAnnotations)
			r.Post("/annotations/undo-delete", s.handleUndoDeleteAnnotations)
			r.Patch("/annotations/batch-label", s.handleRenameAnnotationBatch)
			r.Post("/annotations/{id}/status", s.handleChangeAnnotationStatus)
			r.Post("/annotations/{id}/promote", s.handlePromoteAnnotationToMission)
			r.Post("/annotations/{id}/link", s.handleLinkAnnotation)
			r.Delete("/annotations/{id}/link", s.handleUnlinkAnnotation)
			r.Post("/operations", s.handleCreateOperation)
			r.Post("/operations/{id}/archive", s.handleArchiveOperation)
			r.Put("/tactical/{callsign}", s.handleSetTacticalAlias)
			r.Delete("/tactical/{callsign}", s.handleDeleteTacticalAlias)
		})

		// Operator endpoints — messages, objects, beacon, annotation transmit
		r.Group(func(r chi.Router) {
			r.Use(RequireRole(session.RoleOperator))
			r.Post("/annotations/{id}/transmit", s.handleTransmitAnnotation)
			r.Delete("/annotations/{id}/transmit", s.handleStopTransmitAnnotation)
			r.Post("/messages", s.handleSendMessage)
			r.Post("/messages/{callsign}/claim", s.handleClaimConversation)
			r.Delete("/messages/{callsign}/claim", s.handleUnclaimConversation)
			r.Post("/beacon", s.handleBeaconNow)
			r.Post("/objects", s.handleCreateObject)
			r.Delete("/objects/{id}", s.handleDeleteObject)
			r.Post("/objects/{id}/kill", s.handleKillObject)
			r.Post("/items", s.handleCreateItem)
			r.Delete("/items/{id}", s.handleDeleteItem)
			r.Post("/items/{id}/kill", s.handleKillItem)
		})

		// Net Control — read endpoints (observer+)
		r.Group(func(r chi.Router) {
			r.Use(RequireRole(session.RoleObserver))
			r.Get("/nets", s.handleGetNets)
			r.Get("/nets/search", s.handleSearchOperators)
			r.Get("/nets/{id}", s.handleGetNet)
			r.Get("/nets/{id}/events", s.handleGetNetEvents)
			r.Get("/nets/{id}/notes", s.handleGetNetNotes)
			r.Get("/nets/{id}/annotations", s.handleGetNetAnnotations)
			r.Get("/nets/{id}/roster/export", s.handleExportRosterCSV)
			r.Get("/nets/{id}/tailgate", s.handleGetNetTailgate)

			// Checkpoint progress — read endpoints (observer+)
			r.Get("/nets/{id}/checkpoints", s.handleGetCheckpoints)
			r.Get("/nets/{id}/progress", s.handleGetProgress)

			// Course closure (internal/course) — read endpoints (observer+)
			r.Get("/nets/{id}/course", s.handleGetCourseState)
			r.Get("/nets/{id}/course/config", s.handleGetCourseConfig)
			r.Get("/nets/{id}/course/shutoffs", s.handleGetShutoffs)
			r.Get("/nets/{id}/course/riders", s.handleGetRiders)
			r.Get("/nets/{id}/course/sweep", s.handleGetSweep)
			r.Get("/nets/{id}/course/stations", s.handleGetCourseStations)

			// NWS weather alerts — per-net watch area (observer+)
			r.Get("/nets/{id}/wxwatch", s.handleGetNetWxWatch)
			r.Get("/nets/{id}/wxwatch/zones", s.handleGetNetWxWatchZones)

			// Net profile / ride config — read endpoints (observer+)
			r.Get("/net-profiles", s.handleGetNetProfiles)
			r.Get("/net-profiles/{id}", s.handleGetNetProfileByID)
			r.Get("/nets/{id}/profile", s.handleGetNetProfileView)
			r.Get("/nets/{id}/ride-config", s.handleGetRideConfig)

			// Ride phase (internal/ride/phase, WP5b) — read endpoint (observer+)
			r.Get("/nets/{id}/ride/phase", s.handleGetRidePhase)

			// Ride mode (internal/ride) — SAG board — read endpoints (observer+)
			r.Get("/nets/{id}/sag", s.handleGetSAGBoard)
			r.Get("/nets/{id}/sag/requests", s.handleGetSAGRequests)
			r.Get("/nets/{id}/sag/requests/{reqId}", s.handleGetSAGRequest)
			r.Get("/nets/{id}/sag/vehicles", s.handleGetSAGVehicles)
			r.Get("/nets/{id}/sag/config", s.handleGetSAGConfig)

			// Ride mode (internal/ride) — supply/medical traffic (WP4) —
			// read endpoints (observer+). Medical is ALWAYS Redacted() here;
			// the unredacted single-fetch is operator-only, below.
			r.Get("/nets/{id}/ride/supply", s.handleRideListSupply)
			r.Get("/nets/{id}/ride/supply/{sid}", s.handleRideGetSupply)
			r.Get("/nets/{id}/ride/supply-catalog", s.handleRideSupplyCatalog)
			r.Get("/nets/{id}/ride/medical", s.handleRideListMedical)

			// Ride reconciliation (internal/ride/reconcile, WP5) — read
			// endpoints (observer+). Rider accounting itself is served by
			// the existing /nets/{id}/course/riders (internal/course, WP3)
			// — Accounting embeds it, so it is not duplicated as a separate
			// route here.
			r.Get("/nets/{id}/ride/accounting", s.handleGetRideAccounting)
			r.Get("/nets/{id}/ride/closeout", s.handleGetRideCloseout)
			r.Get("/nets/{id}/ride/shift-summaries", s.handleGetShiftSummaries)
			r.Get("/nets/{id}/ride/shift-summaries/{sid}", s.handleGetShiftSummary)
			r.Get("/nets/{id}/ride/shift-summaries/{sid}/export", s.handleExportShiftSummaryCSV)
			r.Get("/nets/{id}/ride/handoff", s.handleGetHandoffItems)
			r.Get("/nets/{id}/ride/handoffs", s.handleGetShiftHandoffs)
			r.Get("/nets/{id}/ride/briefing", s.handleGetBriefing)
			r.Get("/nets/{id}/ics211", s.handleGetICS211)
			r.Get("/nets/{id}/ics211/export", s.handleExportICS211CSV)
			r.Get("/nets/{id}/ics214", s.handleGetICS214)
			r.Get("/nets/{id}/ics214/export", s.handleExportICS214CSV)
		})

		// NWS weather alerts — read endpoints (observer+). All wx routes
		// answer 503 {"error":"nws alerts not available"} when the feature
		// was never enabled (tile-cache pattern). /wx/zones/search is
		// registered before /wx/zones/{ugc} so "search" is never captured
		// as a UGC path param.
		r.Group(func(r chi.Router) {
			r.Use(RequireRole(session.RoleObserver))
			r.Get("/wx/alerts", s.handleGetWxAlerts)
			r.Get("/wx/alerts/{id}", s.handleGetWxAlert)
			r.Get("/wx/status", s.handleGetWxStatus)
			r.Get("/wx/footprint", s.handleGetWxFootprint)
			r.Get("/wx/event-types", s.handleGetWxEventTypes)
			r.Get("/wx/zones/search", s.handleSearchWxZones)
			r.Get("/wx/zones/{ugc}", s.handleGetWxZone)
			r.Post("/wx/alerts/{id}/ack", s.handleAckWxAlert)
		})

		// Net Control — write endpoints (operator+)
		r.Group(func(r chi.Router) {
			r.Use(RequireRole(session.RoleOperator))
			r.Post("/nets", s.handleCreateNet)
			r.Post("/nets/{id}/open", s.handleOpenNet)
			r.Post("/nets/{id}/close", s.handleCloseNet)
			r.Post("/nets/{id}/transfer", s.handleTransferNCS)
			r.Post("/nets/{id}/opsview", s.handleSetOpsView)
			r.Post("/nets/{id}/checkin", s.handleCheckIn)
			r.Put("/nets/{id}/checkin/{ciId}", s.handleUpdateCheckIn)
			r.Post("/nets/{id}/checkout/{ciId}", s.handleCheckOut)
			r.Post("/nets/{id}/checkin/{ciId}/recheckin", s.handleReCheckIn)
			r.Post("/nets/{id}/missions", s.handleCreateMission)
			r.Put("/nets/{id}/missions/{mId}", s.handleUpdateMission)
			r.Post("/nets/{id}/missions/{mId}/operators/{ciId}", s.handleAssignMissionOperator)
			r.Delete("/nets/{id}/missions/{mId}/operators/{ciId}", s.handleUnassignMissionOperator)
			r.Post("/nets/{id}/notes", s.handleAddNetNote)
			r.Patch("/nets/{id}/notes/{noteId}/pin", s.handleToggleNotePin)
			r.Post("/nets/{id}/rollcall", s.handleStartRollCall)
			r.Post("/nets/{id}/rollcall/close", s.handleCloseRollCall)
			r.Post("/nets/{id}/rollcall/{ciId}", s.handleRecordRollCallResponse)
			r.Post("/nets/{id}/checkin/{ciId}/assign", s.handleAssignMission)
			r.Delete("/nets/{id}/checkin/{ciId}/assign", s.handleUnassignMission)
			r.Post("/nets/{id}/checkin/{ciId}/devices", s.handleAddTrackedStation)
			r.Delete("/nets/{id}/checkin/{ciId}/devices/{callsign}", s.handleRemoveTrackedStation)
			r.Put("/nets/{id}/checkpoints/{cpId}/meta", s.handleUpdateCheckpointMeta)
			r.Post("/nets/{id}/checkpoints/{cpId}/passages", s.handleLogPassage)
			r.Post("/nets/{id}/annotations/import", s.handleImportNetAnnotations)
			r.Post("/nets/{id}/annotations/copy/{sourceNetId}", s.handleCopyNetAnnotations)
			r.Post("/nets/{id}/pin/{callsign}", s.handlePinStation)
			r.Delete("/nets/{id}/pin/{callsign}", s.handleUnpinStation)
			r.Put("/nets/{id}/tailgate", s.handlePutNetTailgate)
			r.Delete("/nets/{id}/tailgate", s.handleDeleteNetTailgate)
			r.Get("/nets/{id}/tailgate/suggestions", s.handleGetTailgateSuggestions)
			r.Put("/nets/{id}/tailgate/associations", s.handlePutTailgateAssociations)
			r.Post("/nets/{id}/tailgate/call", s.handleTailgateCall)
			r.Get("/users/me/phone", s.handleGetMyPhone)
			r.Put("/users/me/phone", s.handlePutMyPhone)
			r.Put("/nets/{id}/pins", s.handleReorderPins)

			// NWS weather alerts — changing the watch area is net-control
			// work, gated the same as ending/handing over the net.
			r.Put("/nets/{id}/wxwatch", s.handleUpdateNetWxWatch)

			// Net profile / ride config — write endpoints (operator+)
			r.Put("/nets/{id}/profile", s.handlePutNetProfile)
			r.Put("/nets/{id}/ride-config", s.handlePutRideConfig)

			// Ride phase (internal/ride/phase, WP5b) — write endpoint
			// (operator+, NCS/Admin-gated like SetProfile/CloseNet).
			r.Post("/nets/{id}/ride/phase", s.handleSetRidePhase)

			// Ride mode (internal/ride) — SAG board — write endpoints (operator+)
			r.Post("/nets/{id}/sag/requests", s.handleCreateSAGRequest)
			r.Put("/nets/{id}/sag/requests/{reqId}", s.handleUpdateSAGRequest)
			r.Post("/nets/{id}/sag/requests/{reqId}/cancel", s.handleCancelSAGRequest)
			r.Post("/nets/{id}/sag/requests/{reqId}/slots", s.handleAddSAGSlot)
			r.Put("/nets/{id}/sag/requests/{reqId}/slots/{slotId}", s.handleUpdateSAGSlot)
			r.Post("/nets/{id}/sag/requests/{reqId}/slots/{slotId}/resolve", s.handleResolveSAGSlot)
			r.Post("/nets/{id}/sag/requests/{reqId}/legs", s.handleDispatchSAGLeg)
			r.Post("/nets/{id}/sag/requests/{reqId}/legs/{legId}/status", s.handleAdvanceSAGLeg)
			r.Post("/nets/{id}/sag/requests/{reqId}/legs/{legId}/load", s.handleLoadSAGSlots)
			r.Post("/nets/{id}/sag/requests/{reqId}/legs/{legId}/deliver", s.handleDeliverSAGSlots)
			r.Post("/nets/{id}/sag/requests/{reqId}/legs/{legId}/release", s.handleReleaseSAGLeg)
			r.Put("/nets/{id}/sag/vehicles/{ciId}", s.handlePutSAGVehicle)

			// Ride mode (internal/ride) — supply/medical traffic (WP4) —
			// write endpoints (operator+). No PUT/free-form edit endpoint:
			// the scripted fields are taken once and read back; corrections
			// go through the readback step or a cancel + re-create.
			r.Get("/nets/{id}/ride/medical/{mid}", s.handleRideGetMedical)
			r.Post("/nets/{id}/ride/supply", s.handleRideCreateSupply)
			r.Post("/nets/{id}/ride/supply/{sid}/items", s.handleRideSupplyItems)
			r.Post("/nets/{id}/ride/supply/{sid}/readback", s.handleRideSupplyReadback)
			r.Post("/nets/{id}/ride/supply/{sid}/relay", s.handleRideSupplyRelay)
			r.Post("/nets/{id}/ride/supply/{sid}/eta", s.handleRideSupplyETA)
			r.Post("/nets/{id}/ride/supply/{sid}/deliver", s.handleRideSupplyDeliver)
			r.Post("/nets/{id}/ride/supply/{sid}/cancel", s.handleRideSupplyCancel)
			r.Post("/nets/{id}/ride/supply/{sid}/merge/{otherSid}", s.handleRideSupplyMerge)
			r.Post("/nets/{id}/ride/medical", s.handleRideCreateMedical)
			r.Post("/nets/{id}/ride/medical/{mid}/readback", s.handleRideMedicalReadback)
			r.Post("/nets/{id}/ride/medical/{mid}/eta", s.handleRideMedicalETA)
			r.Post("/nets/{id}/ride/medical/{mid}/on-scene", s.handleRideMedicalOnScene)
			r.Post("/nets/{id}/ride/medical/{mid}/depart", s.handleRideMedicalDepart)
			r.Post("/nets/{id}/ride/medical/{mid}/release", s.handleRideMedicalRelease)
			r.Post("/nets/{id}/ride/medical/{mid}/cancel", s.handleRideMedicalCancel)

			// Ride reconciliation (internal/ride/reconcile, WP5) — write
			// endpoints (operator+).
			r.Post("/nets/{id}/ride/shift-summaries", s.handleCreateShiftSummary)
			r.Put("/nets/{id}/ride/shift-summaries/{sid}", s.handleUpdateShiftSummary)
			r.Post("/nets/{id}/ride/shift-summaries/{sid}/file", s.handleFileShiftSummary)
			r.Post("/nets/{id}/ride/handoff", s.handleAddHandoffItem)
			r.Patch("/nets/{id}/ride/handoff/{hid}", s.handleUpdateHandoffItem)
			r.Post("/nets/{id}/ride/handoff/ack", s.handleAckHandoff)
			r.Post("/nets/{id}/ride/closeout", s.handlePostRideCloseout)

			// Course closure (internal/course) — write endpoints (operator+)
			r.Put("/nets/{id}/course/config", s.handlePutCourseConfig)
			r.Post("/nets/{id}/course/shutoffs", s.handleCreateShutoff)
			r.Put("/nets/{id}/course/shutoffs/{sId}", s.handleUpdateShutoff)
			r.Delete("/nets/{id}/course/shutoffs/{sId}", s.handleDeleteShutoff)
			r.Post("/nets/{id}/course/shutoffs/{sId}/fire", s.handleFireShutoff)
			r.Post("/nets/{id}/course/shutoffs/{sId}/cancel", s.handleCancelShutoff)
			r.Post("/nets/{id}/course/shutoffs/{sId}/reinstate", s.handleReinstateShutoff)
			r.Post("/nets/{id}/course/riders", s.handleRecordRider)
			r.Post("/nets/{id}/course/riders/{rId}/status", s.handleSetRiderStatus)
			r.Post("/nets/{id}/course/sweep", s.handleReportSweep)
			r.Post("/nets/{id}/course/stations/{cpId}/riders-clear", s.handleStationRidersClear)
			r.Post("/nets/{id}/course/stations/{cpId}/sweep-passed", s.handleStationSweepPassed)
			r.Post("/nets/{id}/course/stations/{cpId}/close", s.handleStationClose)
			r.Post("/nets/{id}/course/stations/{cpId}/reopen", s.handleStationReopen)
		})

		// NWS weather alerts — write endpoints (operator+)
		r.Group(func(r chi.Router) {
			r.Use(RequireRole(session.RoleOperator))
			r.Post("/wx/alerts/{id}/ack-net", s.handleAckWxAlertForNet)
			r.Post("/wx/alerts/{id}/relay", s.handleRelayWxAlert)
			r.Post("/wx/refresh", s.handleWxRefresh)
		})

		// Tile cache — preload/estimate (operator+)
		r.Group(func(r chi.Router) {
			r.Use(RequireRole(session.RoleOperator))
			r.Post("/tiles/cache", s.handleTilePreload)
			r.Post("/tiles/estimate", s.handleTileEstimate)
		})

		// what3words proxy — operator+ (the role that creates missions)
		r.Group(func(r chi.Router) {
			r.Use(RequireRole(session.RoleOperator))
			r.Get("/w3w/resolve", s.handleW3WResolve)
			r.Get("/w3w/suggest", s.handleW3WSuggest)
			r.Get("/w3w/reverse", s.handleW3WReverse)
		})

		// what3words status — observer+ so a read-only panel can hide the
		// affordance correctly.
		r.Group(func(r chi.Router) {
			r.Use(RequireRole(session.RoleObserver))
			r.Get("/w3w/status", s.handleW3WStatus)
		})

		// Admin endpoints — user management
		r.Group(func(r chi.Router) {
			r.Use(RequireRole(session.RoleAdmin))
			r.Put("/users/{id}/role", s.handleUpdateUserRole)
			r.Delete("/users/{id}", s.handleRemoveUser)
			r.Post("/session/approve", s.handleApproveUser)
			r.Post("/session/deny", s.handleDenyUser)
			r.Get("/session/pending", s.handleGetPending)
		})

		// Settings endpoints — admin only
		r.Group(func(r chi.Router) {
			r.Use(RequireRole(session.RoleAdmin))
			r.Get("/settings", s.handleGetSettings)
			r.Get("/serial-ports", s.handleListSerialPorts)
			r.Get("/kiss-tncs", s.handleListKissTNCs)
			r.Put("/settings/station", s.handleUpdateStation)
			r.Put("/settings/server", s.handleUpdateServer)
			r.Put("/settings/transports", s.handleUpdateTransports)
			r.Put("/settings/beacon", s.handleUpdateBeacon)
			r.Put("/settings/gps", s.handleUpdateGPS)
			r.Put("/settings/session", s.handleUpdateSession)
			r.Put("/settings/logging", s.handleUpdateLogging)
			r.Put("/settings/weather", s.handleUpdateWeather)
			r.Put("/settings/tilecache", s.handleUpdateTileCache)
			r.Put("/settings/what3words", s.handleUpdateWhat3Words)
			r.Delete("/settings/what3words/key", s.handleDeleteWhat3WordsKey)
			r.Put("/settings/wxalerts", s.handleUpdateWxAlerts)
			// Tailgate app link (#123, #124)
			r.Get("/settings/tailgate", s.handleGetTailgateSettings)
			r.Delete("/settings/tailgate", s.handleTailgateUnlink)
			r.Post("/settings/tailgate/preview", s.handleTailgatePreview)
			r.Post("/settings/tailgate/preview/{id}/confirm", s.handleTailgateConfirm)
			r.Post("/settings/tailgate/check", s.handleTailgateCheck)
			r.Put("/settings/tailgate/transport", s.handleTailgateTransport)
		})
	})

	// Tile proxy endpoint — no auth, serves images directly
	if s.tileCache != nil {
		s.router.Get("/tiles/{z}/{x}/{y}", s.handleTileProxy)
	}

	// WebSocket endpoint
	var sessionLookup ws.SessionLookup
	if s.sessions != nil {
		sessionLookup = func(token string) (string, bool) {
			user, ok := s.sessions.Get(token)
			if !ok {
				return "", false
			}
			s.sessions.Touch(token)
			return user.ID, true
		}
	}
	s.router.Get("/ws", ws.HandleWS(s.hub, func(to, body string) error {
		if s.msgEngine == nil {
			return nil
		}
		_, err := s.msgEngine.Send(to, body)
		return err
	}, sessionLookup))
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleGetStations(w http.ResponseWriter, r *http.Request) {
	// Support bounds query: ?bounds=south,west,north,east
	boundsStr := r.URL.Query().Get("bounds")
	if boundsStr != "" {
		parts := strings.Split(boundsStr, ",")
		if len(parts) == 4 {
			south, _ := strconv.ParseFloat(parts[0], 64)
			west, _ := strconv.ParseFloat(parts[1], 64)
			north, _ := strconv.ParseFloat(parts[2], 64)
			east, _ := strconv.ParseFloat(parts[3], 64)
			stations := s.tracker.InArea(south, west, north, east)
			writeJSON(w, http.StatusOK, stations)
			return
		}
	}

	// Support search: ?q=prefix
	query := r.URL.Query().Get("q")
	if query != "" {
		stations := s.tracker.Search(query)
		writeJSON(w, http.StatusOK, stations)
		return
	}

	stations := s.tracker.All()
	writeJSON(w, http.StatusOK, stations)
}

func (s *Server) handleGetStation(w http.ResponseWriter, r *http.Request) {
	callsign := chi.URLParam(r, "callsign")
	st, ok := s.tracker.Get(callsign)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "station not found"})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleGetMessages(w http.ResponseWriter, _ *http.Request) {
	if s.msgEngine == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	convos := s.msgEngine.Conversations()
	writeJSON(w, http.StatusOK, convos)
}

func (s *Server) handleGetMessagesForCallsign(w http.ResponseWriter, r *http.Request) {
	callsign := chi.URLParam(r, "callsign")
	if s.msgEngine == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	msgs := s.msgEngine.Messages(callsign)
	writeJSON(w, http.StatusOK, msgs)
}

func (s *Server) handleGetBulletins(w http.ResponseWriter, _ *http.Request) {
	if s.msgEngine == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	writeJSON(w, http.StatusOK, s.msgEngine.Bulletins())
}

func (s *Server) handleSendMessage(w http.ResponseWriter, r *http.Request) {
	if s.msgEngine == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "message engine not available"})
		return
	}

	var req struct {
		To   string  `json:"to"`
		Body string  `json:"body"`
		Path *string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	if req.To == "" || req.Body == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "to and body are required"})
		return
	}

	var (
		msg *message.Message
		err error
	)
	if req.Path != nil {
		msg, err = s.msgEngine.SendWithPath(req.To, req.Body, *req.Path)
	} else {
		msg, err = s.msgEngine.Send(req.To, req.Body)
	}
	if err != nil {
		status := http.StatusInternalServerError
		if req.Path != nil && strings.HasPrefix(err.Error(), "path:") {
			status = http.StatusBadRequest
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, msg)

	if s.actLogger != nil {
		user, _ := UserFromContext(r.Context())
		s.actLogger.Log(activity.Entry{
			Timestamp: time.Now(),
			UserID:    user.ID,
			UserName:  user.Name,
			Action:    activity.ActionMessageSent,
			Target:    req.To,
		})
	}
}

func (s *Server) handleClaimConversation(w http.ResponseWriter, r *http.Request) {
	if s.msgEngine == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "message engine not available"})
		return
	}

	callsign := chi.URLParam(r, "callsign")

	var req struct {
		UserID   string `json:"userId"`
		UserName string `json:"userName"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if req.UserID == "" || req.UserName == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "userId and userName are required"})
		return
	}

	if err := s.msgEngine.ClaimConversation(callsign, req.UserID, req.UserName); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"callsign":    callsign,
		"claimedBy":   req.UserID,
		"claimedName": req.UserName,
	})

	if s.actLogger != nil {
		user, _ := UserFromContext(r.Context())
		s.actLogger.Log(activity.Entry{
			Timestamp: time.Now(),
			UserID:    user.ID,
			UserName:  user.Name,
			Action:    activity.ActionMessageClaimed,
			Target:    callsign,
		})
	}
}

func (s *Server) handleUnclaimConversation(w http.ResponseWriter, r *http.Request) {
	if s.msgEngine == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "message engine not available"})
		return
	}

	callsign := chi.URLParam(r, "callsign")
	if err := s.msgEngine.UnclaimConversation(callsign); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"callsign": callsign, "status": "unclaimed"})
}

// handleMarkConversationRead clears the unread badge for a conversation.
//
// The request body is deliberately ignored — the frontend post() helper always
// sends one, and decoding it would only add a 400 path for no benefit. The
// callsign is used verbatim: engine conversation keys are SSID-suffixed source
// callsigns, so normalizing here would 200 while clearing nothing.
func (s *Server) handleMarkConversationRead(w http.ResponseWriter, r *http.Request) {
	if s.msgEngine == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "message engine not available"})
		return
	}

	callsign := chi.URLParam(r, "callsign")
	readAt := time.Now().UTC()

	conv, err := s.msgEngine.MarkRead(callsign, readAt)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	// Persist synchronously here, not in the event bridge: engine emits are
	// non-blocking and may be dropped, which would lose the read marker.
	// Persist the engine-returned value — it may have been clamped forward.
	if s.store != nil && conv.LastReadAt != nil {
		if err := s.store.SaveConversationRead(callsign, *conv.LastReadAt); err != nil {
			log.Printf("[server] save conversation read: %v", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}

	// Deliberately NOT written to the activity log. A read receipt fires again
	// every time a message lands on an open thread, for every viewing client;
	// logging it would bury the operational record (and its ICS-309 export)
	// under hundreds of rows that record nothing an operator did.
	writeJSON(w, http.StatusOK, map[string]any{
		"callsign":    callsign,
		"unreadCount": 0,
		"lastReadAt":  conv.LastReadAt,
	})
}

func (s *Server) handleGetTransports(w http.ResponseWriter, _ *http.Request) {
	statuses := s.transports.Statuses()
	writeJSON(w, http.StatusOK, statuses)
}

func (s *Server) handleBeaconNow(w http.ResponseWriter, r *http.Request) {
	if s.beaconMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "beaconing not configured"})
		return
	}
	if err := s.beaconMgr.BeaconNow(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "beacon sent"})

	if s.actLogger != nil {
		user, _ := UserFromContext(r.Context())
		s.actLogger.Log(activity.Entry{
			Timestamp: time.Now(),
			UserID:    user.ID,
			UserName:  user.Name,
			Action:    activity.ActionBeaconSent,
			Details:   "manual",
		})
	}
}

func (s *Server) handleGetConfig(w http.ResponseWriter, _ *http.Request) {
	needsSetup := false
	messagePath := "WIDE1-1,WIDE2-1"
	beaconPath := "WIDE1-1,WIDE2-1"
	if s.configMgr != nil {
		st := s.configMgr.Get().Station
		needsSetup = st.Callsign == "N0CALL"
		messagePath = st.MessagePath
		beaconPath = st.BeaconPath
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"transports":  len(s.transports.Statuses()),
		"wsClients":   s.hub.ClientCount(),
		"authMode":    "invite",
		"needsSetup":  needsSetup,
		"messagePath": messagePath,
		"beaconPath":  beaconPath,
	})
}

// --- Session handlers ---

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if s.sessions == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "sessions not configured"})
		return
	}

	var req struct {
		Name       string `json:"name"`
		PIN        string `json:"pin"`
		SavedToken string `json:"savedToken"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	if strings.TrimSpace(req.Name) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name is required"})
		return
	}

	user, err := s.sessions.Create(strings.TrimSpace(req.Name), session.CreateOpts{
		PIN:   req.PIN,
		Token: req.SavedToken,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	if s.actLogger != nil {
		s.actLogger.Log(activity.Entry{
			Timestamp: user.ConnectedAt,
			UserID:    user.ID,
			UserName:  user.Name,
			Action:    activity.ActionSessionStarted,
		})
	}

	writeJSON(w, http.StatusOK, user)
}

func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	user, ok := UserFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "not authenticated"})
		return
	}
	writeJSON(w, http.StatusOK, user)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	user, ok := UserFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "not authenticated"})
		return
	}

	if s.sessions != nil {
		s.sessions.Remove(user.ID)
	}

	if s.actLogger != nil {
		s.actLogger.Log(activity.Entry{
			Timestamp: time.Now(),
			UserID:    user.ID,
			UserName:  user.Name,
			Action:    activity.ActionSessionEnded,
		})
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "logged out"})
}

func (s *Server) handleApproveUser(w http.ResponseWriter, r *http.Request) {
	if s.sessions == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "sessions not configured"})
		return
	}

	var req struct {
		UserID string       `json:"userId"`
		Role   session.Role `json:"role"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if req.UserID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "userId is required"})
		return
	}
	if session.RoleLevel(req.Role) < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid role"})
		return
	}

	user, err := s.sessions.Approve(req.UserID, req.Role)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}

	if s.actLogger != nil {
		admin, _ := UserFromContext(r.Context())
		s.actLogger.Log(activity.Entry{
			Timestamp: time.Now(),
			UserID:    admin.ID,
			UserName:  admin.Name,
			Action:    "access_approved",
			Target:    user.Name,
			Details:   string(req.Role),
		})
	}

	writeJSON(w, http.StatusOK, user)
}

func (s *Server) handleDenyUser(w http.ResponseWriter, r *http.Request) {
	if s.sessions == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "sessions not configured"})
		return
	}

	var req struct {
		UserID string `json:"userId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if req.UserID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "userId is required"})
		return
	}

	if err := s.sessions.Deny(req.UserID); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}

	if s.actLogger != nil {
		admin, _ := UserFromContext(r.Context())
		s.actLogger.Log(activity.Entry{
			Timestamp: time.Now(),
			UserID:    admin.ID,
			UserName:  admin.Name,
			Action:    "access_denied",
			Target:    req.UserID,
		})
	}

	writeJSON(w, http.StatusOK, map[string]string{"userId": req.UserID, "status": "denied"})
}

func (s *Server) handleGetPending(w http.ResponseWriter, r *http.Request) {
	if s.sessions == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	writeJSON(w, http.StatusOK, s.sessions.Pending())
}

func (s *Server) handleGetUsers(w http.ResponseWriter, r *http.Request) {
	if s.sessions == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}

	users := s.sessions.All()
	// Strip tokens — only show public info
	type publicUser struct {
		ID          string         `json:"id"`
		Name        string         `json:"name"`
		Role        session.Role   `json:"role"`
		Status      session.Status `json:"status"`
		Callsign    string         `json:"callsign,omitempty"`
		ConnectedAt time.Time      `json:"connectedAt"`
	}
	result := make([]publicUser, len(users))
	for i, u := range users {
		result[i] = publicUser{
			ID:          u.ID,
			Name:        u.Name,
			Role:        u.Role,
			Status:      u.Status,
			Callsign:    u.Callsign,
			ConnectedAt: u.ConnectedAt,
		}
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleUpdateUserRole(w http.ResponseWriter, r *http.Request) {
	if s.sessions == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "sessions not configured"})
		return
	}

	id := chi.URLParam(r, "id")

	var req struct {
		Role session.Role `json:"role"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	if session.RoleLevel(req.Role) < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid role"})
		return
	}

	if err := s.sessions.UpdateRole(id, req.Role); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"id": id, "role": string(req.Role)})
}

func (s *Server) handleRemoveUser(w http.ResponseWriter, r *http.Request) {
	if s.sessions == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "sessions not configured"})
		return
	}

	id := chi.URLParam(r, "id")
	if err := s.sessions.Remove(id); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"id": id, "status": "removed"})
}

// --- Object/Item handlers ---

func (s *Server) handleGetObjects(w http.ResponseWriter, _ *http.Request) {
	if s.objManager == nil {
		writeJSON(w, http.StatusOK, map[string]any{"own": []any{}, "received": []any{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"own":      s.objManager.OwnObjects(),
		"received": s.objManager.ReceivedObjects(),
	})
}

func (s *Server) handleCreateObject(w http.ResponseWriter, r *http.Request) {
	if s.objManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "object manager not available"})
		return
	}

	var req struct {
		Name        string  `json:"name"`
		Lat         float64 `json:"lat"`
		Lon         float64 `json:"lon"`
		SymbolTable string  `json:"symbolTable"`
		SymbolCode  string  `json:"symbolCode"`
		Comment     string  `json:"comment"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if req.Name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name is required"})
		return
	}

	symTable := byte('/')
	symCode := byte('-')
	if len(req.SymbolTable) > 0 {
		symTable = req.SymbolTable[0]
	}
	if len(req.SymbolCode) > 0 {
		symCode = req.SymbolCode[0]
	}

	obj, err := s.objManager.CreateObject(object.Object{
		Name:    req.Name,
		Lat:     req.Lat,
		Lon:     req.Lon,
		Symbol:  aprs.Symbol{Table: symTable, Code: symCode},
		Comment: req.Comment,
		Live:    true,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, obj)

	if s.actLogger != nil {
		user, _ := UserFromContext(r.Context())
		s.actLogger.Log(activity.Entry{
			Timestamp: time.Now(),
			UserID:    user.ID,
			UserName:  user.Name,
			Action:    activity.ActionObjectCreated,
			Target:    obj.Name,
		})
	}
}

func (s *Server) handleDeleteObject(w http.ResponseWriter, r *http.Request) {
	if s.objManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "object manager not available"})
		return
	}
	id := chi.URLParam(r, "id")
	if err := s.objManager.DeleteObject(id); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleKillObject(w http.ResponseWriter, r *http.Request) {
	if s.objManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "object manager not available"})
		return
	}
	id := chi.URLParam(r, "id")
	if err := s.objManager.KillObject(id); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "killed"})

	if s.actLogger != nil {
		user, _ := UserFromContext(r.Context())
		s.actLogger.Log(activity.Entry{
			Timestamp: time.Now(),
			UserID:    user.ID,
			UserName:  user.Name,
			Action:    activity.ActionObjectKilled,
			Target:    id,
		})
	}
}

func (s *Server) handleGetItems(w http.ResponseWriter, _ *http.Request) {
	if s.objManager == nil {
		writeJSON(w, http.StatusOK, map[string]any{"own": []any{}, "received": []any{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"own":      s.objManager.OwnItems(),
		"received": s.objManager.ReceivedItems(),
	})
}

func (s *Server) handleCreateItem(w http.ResponseWriter, r *http.Request) {
	if s.objManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "object manager not available"})
		return
	}

	var req struct {
		Name        string  `json:"name"`
		Lat         float64 `json:"lat"`
		Lon         float64 `json:"lon"`
		SymbolTable string  `json:"symbolTable"`
		SymbolCode  string  `json:"symbolCode"`
		Comment     string  `json:"comment"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if req.Name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name is required"})
		return
	}

	symTable := byte('/')
	symCode := byte('-')
	if len(req.SymbolTable) > 0 {
		symTable = req.SymbolTable[0]
	}
	if len(req.SymbolCode) > 0 {
		symCode = req.SymbolCode[0]
	}

	item, err := s.objManager.CreateItem(object.Item{
		Name:    req.Name,
		Lat:     req.Lat,
		Lon:     req.Lon,
		Symbol:  aprs.Symbol{Table: symTable, Code: symCode},
		Comment: req.Comment,
		Live:    true,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleDeleteItem(w http.ResponseWriter, r *http.Request) {
	if s.objManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "object manager not available"})
		return
	}
	id := chi.URLParam(r, "id")
	if err := s.objManager.DeleteItem(id); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleKillItem(w http.ResponseWriter, r *http.Request) {
	if s.objManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "object manager not available"})
		return
	}
	id := chi.URLParam(r, "id")
	if err := s.objManager.KillItem(id); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "killed"})
}

// --- Annotation handlers ---

// annotationWithTx wraps an annotation with runtime transmitting state.
type annotationWithTx struct {
	store.Annotation
	Transmitting bool `json:"transmitting"`
}

func (s *Server) addTransmitState(anns []annotation.Annotation) []annotationWithTx {
	result := make([]annotationWithTx, len(anns))
	for i, a := range anns {
		result[i] = annotationWithTx{
			Annotation:   a,
			Transmitting: s.annMgr.IsTransmitting(a.ID),
		}
	}
	return result
}

func (s *Server) handleGetAnnotations(w http.ResponseWriter, r *http.Request) {
	if s.annMgr == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}

	q := r.URL.Query()
	filter := store.AnnotationFilter{
		Category:       q.Get("category"),
		Status:         q.Get("status"),
		Priority:       q.Get("priority"),
		OperationID:    q.Get("operationId"),
		BatchID:        q.Get("batchId"),
		IncludeExpired: q.Get("includeExpired") == "true",
	}

	// Use filtered query if any filter param is set.
	if filter.Category != "" || filter.Status != "" || filter.Priority != "" || filter.OperationID != "" || filter.BatchID != "" || filter.IncludeExpired {
		writeJSON(w, http.StatusOK, s.addTransmitState(s.annMgr.AllFiltered(filter)))
		return
	}

	writeJSON(w, http.StatusOK, s.addTransmitState(s.annMgr.All()))
}

func (s *Server) handleCreateAnnotation(w http.ResponseWriter, r *http.Request) {
	if s.annMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "annotations not available"})
		return
	}

	var req annotation.Annotation
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	if req.BatchID != "" && !validBatchID.MatchString(req.BatchID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid batchId"})
		return
	}
	req.BatchLabel = clampBatchLabel(req.BatchLabel)

	// Set creator attribution from session
	if user, ok := UserFromContext(r.Context()); ok {
		req.CreatedBy = user.ID
		req.CreatedByName = user.Name
	}

	ann, err := s.annMgr.Create(req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusCreated, ann)

	if s.actLogger != nil {
		user, _ := UserFromContext(r.Context())
		s.actLogger.Log(activity.Entry{
			Timestamp: time.Now(),
			UserID:    user.ID,
			UserName:  user.Name,
			Action:    activity.ActionAnnotationCreated,
			Target:    ann.Label,
		})
	}
}

func (s *Server) handleUpdateAnnotation(w http.ResponseWriter, r *http.Request) {
	if s.annMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "annotations not available"})
		return
	}

	id := chi.URLParam(r, "id")

	// Fetch the existing annotation so omitted fields are preserved (partial update).
	existing, found := s.annMgr.Get(id)
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "annotation not found"})
		return
	}

	updated := *existing
	if err := json.NewDecoder(r.Body).Decode(&updated); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	updated.ID = id // ensure ID cannot be changed
	// Batch membership is immutable — it is set at creation and changed only by
	// the dedicated rename endpoint.
	updated.BatchID = existing.BatchID
	updated.BatchLabel = existing.BatchLabel

	ann, err := s.annMgr.Update(updated)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, ann)
}

func (s *Server) handleDeleteAnnotation(w http.ResponseWriter, r *http.Request) {
	if s.annMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "annotations not available"})
		return
	}

	id := chi.URLParam(r, "id")
	if err := s.annMgr.Delete(id); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})

	if s.actLogger != nil {
		user, _ := UserFromContext(r.Context())
		s.actLogger.Log(activity.Entry{
			Timestamp: time.Now(),
			UserID:    user.ID,
			UserName:  user.Name,
			Action:    activity.ActionAnnotationDeleted,
			Target:    id,
		})
	}
}

func (s *Server) handleChangeAnnotationStatus(w http.ResponseWriter, r *http.Request) {
	if s.annMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "annotations not available"})
		return
	}

	id := chi.URLParam(r, "id")

	var req struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if strings.TrimSpace(req.Status) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "status is required"})
		return
	}

	ann, err := s.annMgr.ChangeStatus(id, req.Status)
	if err != nil {
		if errors.Is(err, course.ErrSweepNotPassed) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error(), "code": "sweep_not_passed"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, ann)

	if s.actLogger != nil {
		user, _ := UserFromContext(r.Context())
		s.actLogger.Log(activity.Entry{
			Timestamp: time.Now(),
			UserID:    user.ID,
			UserName:  user.Name,
			Action:    activity.ActionAnnotationStatusChanged,
			Target:    ann.Label,
			Details:   req.Status,
		})
	}
}

func (s *Server) handlePromoteAnnotationToMission(w http.ResponseWriter, r *http.Request) {
	if s.annMgr == nil || s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "annotations or net control not available"})
		return
	}

	id := chi.URLParam(r, "id")
	ann, found := s.annMgr.Get(id)
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "annotation not found"})
		return
	}

	if len(ann.MissionIDs) > 0 {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "annotation already linked to a mission"})
		return
	}

	// Find an active net to create the mission in.
	nets := s.netMgr.GetNets()
	var activeNet *store.Net
	for _, n := range nets {
		if n.Status == "open" {
			activeNet = &n
			break
		}
	}
	if activeNet == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no active net for mission creation"})
		return
	}

	// Extract lat/lon from GeoJSON geometry.
	type geomCoords struct {
		Coordinates []float64 `json:"coordinates"`
	}
	var gc geomCoords
	if err := json.Unmarshal([]byte(ann.Geometry), &gc); err != nil || len(gc.Coordinates) < 2 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cannot extract coordinates from annotation geometry"})
		return
	}
	lon, lat := gc.Coordinates[0], gc.Coordinates[1]

	mission, err := s.netMgr.CreateMission(store.NetMission{
		NetID:       activeNet.ID,
		Title:       ann.Label,
		Description: ann.Description,
		Priority:    ann.Priority,
		Status:      "open",
		Lat:         &lat,
		Lon:         &lon,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	// Link the annotation to the new mission.
	existing := *ann
	existing.MissionIDs = []string{mission.ID}
	updated, err := s.annMgr.Update(existing)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"annotation": updated, "mission": mission})

	if s.actLogger != nil {
		user, _ := UserFromContext(r.Context())
		s.actLogger.Log(activity.Entry{
			Timestamp: time.Now(),
			UserID:    user.ID,
			UserName:  user.Name,
			Action:    "annotation_promoted",
			Target:    ann.Label,
			Details:   mission.ID,
		})
	}
}

func (s *Server) handleLinkAnnotation(w http.ResponseWriter, r *http.Request) {
	if s.annMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "annotations not available"})
		return
	}

	id := chi.URLParam(r, "id")

	var req struct {
		MissionID string `json:"missionId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.MissionID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missionId required"})
		return
	}

	ann, err := s.annMgr.AddMissionLink(id, req.MissionID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, ann)
}

func (s *Server) handleUnlinkAnnotation(w http.ResponseWriter, r *http.Request) {
	if s.annMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "annotations not available"})
		return
	}

	id := chi.URLParam(r, "id")

	// Check for specific missionId to unlink (query param).
	missionID := r.URL.Query().Get("missionId")
	if missionID != "" {
		ann, err := s.annMgr.RemoveMissionLink(id, missionID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, ann)
		return
	}

	// No missionId specified — clear all links.
	ann, err := s.annMgr.ClearMissionLink(id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, ann)
}

func (s *Server) handleGetAnnotationTemplates(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, annotation.AllTemplates())
}

func (s *Server) handleGetOperations(w http.ResponseWriter, _ *http.Request) {
	if s.annMgr == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	writeJSON(w, http.StatusOK, s.annMgr.AllOperations())
}

func (s *Server) handleGetOperation(w http.ResponseWriter, r *http.Request) {
	if s.annMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "annotations not available"})
		return
	}

	id := chi.URLParam(r, "id")
	op, ok := s.annMgr.GetOperation(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "operation not found"})
		return
	}
	writeJSON(w, http.StatusOK, op)
}

func (s *Server) handleCreateOperation(w http.ResponseWriter, r *http.Request) {
	if s.annMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "annotations not available"})
		return
	}

	var req store.Operation
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	if user, ok := UserFromContext(r.Context()); ok {
		req.CreatedBy = user.ID
	}

	op, err := s.annMgr.CreateOperation(req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusCreated, op)
}

func (s *Server) handleArchiveOperation(w http.ResponseWriter, r *http.Request) {
	if s.annMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "annotations not available"})
		return
	}

	id := chi.URLParam(r, "id")
	if err := s.annMgr.ArchiveOperation(id); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	op, _ := s.annMgr.GetOperation(id)
	writeJSON(w, http.StatusOK, op)
}

func (s *Server) handleTransmitAnnotation(w http.ResponseWriter, r *http.Request) {
	if s.annMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "annotations not available"})
		return
	}

	id := chi.URLParam(r, "id")
	ann, err := s.annMgr.PromoteToObject(id)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, annotationWithTx{Annotation: *ann, Transmitting: true})

	if s.actLogger != nil {
		user, _ := UserFromContext(r.Context())
		s.actLogger.Log(activity.Entry{
			Timestamp: time.Now(),
			UserID:    user.ID,
			UserName:  user.Name,
			Action:    activity.ActionAnnotationTransmitted,
			Target:    ann.Label,
		})
	}
}

func (s *Server) handleStopTransmitAnnotation(w http.ResponseWriter, r *http.Request) {
	if s.annMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "annotations not available"})
		return
	}

	id := chi.URLParam(r, "id")
	if err := s.annMgr.StopTransmitting(id); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "stopped"})

	if s.actLogger != nil {
		user, _ := UserFromContext(r.Context())
		s.actLogger.Log(activity.Entry{
			Timestamp: time.Now(),
			UserID:    user.ID,
			UserName:  user.Name,
			Action:    activity.ActionAnnotationStopTransmit,
			Target:    id,
		})
	}
}

// --- Tactical alias handlers ---

func (s *Server) handleGetTacticalAliases(w http.ResponseWriter, _ *http.Request) {
	if s.store == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	aliases, err := s.store.LoadTacticalAliases()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if aliases == nil {
		aliases = []store.TacticalAlias{}
	}
	writeJSON(w, http.StatusOK, aliases)
}

func (s *Server) handleSetTacticalAlias(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "store not available"})
		return
	}

	callsign := chi.URLParam(r, "callsign")

	var req struct {
		Alias string `json:"alias"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if strings.TrimSpace(req.Alias) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "alias is required"})
		return
	}

	alias := store.TacticalAlias{
		Callsign:   strings.ToUpper(callsign),
		Alias:      strings.TrimSpace(req.Alias),
		AssignedBy: "ui",
		UpdatedAt:  time.Now().UTC(),
	}

	if err := s.store.SaveTacticalAlias(alias); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, alias)

	// Broadcast via WebSocket.
	s.broadcastTactical("tactical_set", alias)

	if s.actLogger != nil {
		user, _ := UserFromContext(r.Context())
		s.actLogger.Log(activity.Entry{
			Timestamp: time.Now(),
			UserID:    user.ID,
			UserName:  user.Name,
			Action:    "tactical_set",
			Target:    alias.Callsign,
			Details:   alias.Alias,
		})
	}
}

func (s *Server) handleDeleteTacticalAlias(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "store not available"})
		return
	}

	callsign := strings.ToUpper(chi.URLParam(r, "callsign"))

	if err := s.store.DeleteTacticalAlias(callsign); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})

	// Broadcast via WebSocket.
	s.broadcastTactical("tactical_removed", map[string]string{"callsign": callsign})

	if s.actLogger != nil {
		user, _ := UserFromContext(r.Context())
		s.actLogger.Log(activity.Entry{
			Timestamp: time.Now(),
			UserID:    user.ID,
			UserName:  user.Name,
			Action:    "tactical_removed",
			Target:    callsign,
		})
	}
}

// --- Weather handlers ---

func (s *Server) handleGetWeatherStations(w http.ResponseWriter, _ *http.Request) {
	if s.store == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	stations, err := s.store.LoadWeatherStations()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if stations == nil {
		stations = []store.WeatherReading{}
	}
	writeJSON(w, http.StatusOK, stations)
}

func (s *Server) handleGetWeatherReadings(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}

	callsign := chi.URLParam(r, "callsign")
	filter := store.WeatherFilter{Callsign: callsign}

	if v := r.URL.Query().Get("since"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			filter.Since = &t
		}
	}
	if v := r.URL.Query().Get("until"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			filter.Until = &t
		}
	}
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			filter.Limit = n
		}
	}

	readings, err := s.store.LoadWeatherReadings(filter)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if readings == nil {
		readings = []store.WeatherReading{}
	}
	writeJSON(w, http.StatusOK, readings)
}

func (s *Server) handleGetWeatherConfig(w http.ResponseWriter, _ *http.Request) {
	s.weatherMu.RLock()
	cfg := s.weatherCfg
	s.weatherMu.RUnlock()
	writeJSON(w, http.StatusOK, cfg)
}

// --- Telemetry handlers ---

func (s *Server) handleGetTelemetryStations(w http.ResponseWriter, _ *http.Request) {
	if s.store == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	stations, err := s.store.LoadTelemetryStations()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if stations == nil {
		stations = []store.TelemetryReading{}
	}
	writeJSON(w, http.StatusOK, stations)
}

func (s *Server) handleGetTelemetryReadings(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		writeJSON(w, http.StatusOK, map[string]any{"readings": []any{}, "params": nil})
		return
	}

	callsign := chi.URLParam(r, "callsign")
	filter := store.TelemetryFilter{Callsign: callsign}

	if v := r.URL.Query().Get("since"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			filter.Since = &t
		}
	}
	if v := r.URL.Query().Get("until"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			filter.Until = &t
		}
	}
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			filter.Limit = n
		}
	}

	readings, err := s.store.LoadTelemetryReadings(filter)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if readings == nil {
		readings = []store.TelemetryReading{}
	}

	// Look up telemetry params from the live station tracker.
	var params *aprs.TelemetryParams
	st, ok := s.tracker.Get(callsign)
	if ok && st.TelemetryParams != nil {
		params = st.TelemetryParams
	}

	writeJSON(w, http.StatusOK, map[string]any{"readings": readings, "params": params})
}

// --- Activity log handlers ---

func (s *Server) handleGetActivity(w http.ResponseWriter, r *http.Request) {
	if s.actLogger == nil {
		writeJSON(w, http.StatusOK, map[string]any{"entries": []any{}, "total": 0})
		return
	}

	filter := store.ActivityFilter{}
	if v := r.URL.Query().Get("since"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			filter.Since = &t
		}
	}
	if v := r.URL.Query().Get("until"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			filter.Until = &t
		}
	}
	if v := r.URL.Query().Get("userId"); v != "" {
		filter.UserID = v
	}
	if v := r.URL.Query().Get("action"); v != "" {
		filter.Action = v
	}
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			filter.Limit = n
		}
	}
	if v := r.URL.Query().Get("offset"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			filter.Offset = n
		}
	}

	// Convert store filter to activity filter.
	af := activity.Filter{
		Since:  filter.Since,
		Until:  filter.Until,
		UserID: filter.UserID,
		Action: filter.Action,
		Offset: filter.Offset,
		Limit:  filter.Limit,
	}

	entries, total, err := s.actLogger.Query(af)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"entries": entries, "total": total})
}

func (s *Server) handleExportActivityCSV(w http.ResponseWriter, r *http.Request) {
	if s.actLogger == nil {
		http.Error(w, "activity logging not available", http.StatusServiceUnavailable)
		return
	}

	// Query all entries (or filtered).
	af := activity.Filter{}
	if v := r.URL.Query().Get("since"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			af.Since = &t
		}
	}
	if v := r.URL.Query().Get("until"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			af.Until = &t
		}
	}

	entries, _, err := s.actLogger.Query(af)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", "attachment; filename=activity.csv")
	activity.ExportCSV(w, entries)
}

// --- ICS-309 handlers ---

func (s *Server) handleGetICS309(w http.ResponseWriter, r *http.Request) {
	if s.msgEngine == nil && s.actLogger == nil {
		writeJSON(w, http.StatusOK, ics309.Report{})
		return
	}

	q := r.URL.Query()
	header := ics309.Header{
		IncidentName: q.Get("incidentName"),
		OperatorName: q.Get("operatorName"),
		StationID:    q.Get("stationId"),
	}

	from, to := s.parseICS309TimeRange(q.Get("from"), q.Get("to"))
	header.DateFrom = from
	header.DateTo = to

	// If netId provided, pre-populate header from net session.
	if netID := q.Get("netId"); netID != "" && s.netMgr != nil {
		if n, ok := s.netMgr.GetNet(netID); ok {
			if header.IncidentName == "" {
				header.IncidentName = n.Name
			}
			if header.StationID == "" {
				header.StationID = n.NCSCallsign
			}
			if n.OpenedAt != nil && q.Get("from") == "" {
				header.DateFrom = *n.OpenedAt
			}
			if n.ClosedAt != nil && q.Get("to") == "" {
				header.DateTo = *n.ClosedAt
			}
		}
	}

	rows := s.buildICS309Rows(header.DateFrom, header.DateTo, q.Get("method"))

	writeJSON(w, http.StatusOK, ics309.Report{Header: header, Rows: rows})
}

// buildICS309Rows merges APRS message rows and relayed-NWS-alert rows into
// one chronological communications log — the log records every way traffic
// moved, not just APRS.
func (s *Server) buildICS309Rows(from, to time.Time, method string) []ics309.Row {
	var rows []ics309.Row
	if s.msgEngine != nil {
		msgs := s.msgEngine.Messages("")
		rows = append(rows, ics309.BuildFromMessages(msgs, from, to, method)...)
	}
	rows = append(rows, s.wxRelayICS309Rows(from, to)...)
	rows = append(rows, s.tailgateCallICS309Rows(from, to)...)
	sort.Slice(rows, func(i, j int) bool { return rows[i].DateTime.Before(rows[j].DateTime) })
	return rows
}

// wxRelayICS309Rows returns ICS-309 rows for every NWS alert relayed to the
// net in [from, to], or nil when no activity logger is wired.
func (s *Server) wxRelayICS309Rows(from, to time.Time) []ics309.Row {
	if s.actLogger == nil {
		return nil
	}
	entries, _, err := s.actLogger.Query(activity.Filter{
		Since: &from, Until: &to, Action: activity.ActionWxAlertRelayed,
	})
	if err != nil {
		log.Printf("[server] query wx relay activity for ics-309: %v", err)
		return nil
	}
	return ics309.BuildFromWxRelays(entries, from, to)
}

// tailgateCallICS309Rows returns ICS-309 rows for every phone call placed
// through Tailgate in [from, to], or nil when no activity logger is wired.
func (s *Server) tailgateCallICS309Rows(from, to time.Time) []ics309.Row {
	if s.actLogger == nil {
		return nil
	}
	entries, _, err := s.actLogger.Query(activity.Filter{
		Since: &from, Until: &to, Action: string(activity.ActionTailgateCall),
	})
	if err != nil {
		log.Printf("[server] query tailgate call activity for ics-309: %v", err)
		return nil
	}
	return ics309.BuildFromTailgateCalls(entries, from, to)
}

func (s *Server) handleExportICS309CSV(w http.ResponseWriter, r *http.Request) {
	if s.msgEngine == nil && s.actLogger == nil {
		http.Error(w, "message engine not available", http.StatusServiceUnavailable)
		return
	}

	q := r.URL.Query()
	header := ics309.Header{
		IncidentName: q.Get("incidentName"),
		OperatorName: q.Get("operatorName"),
		StationID:    q.Get("stationId"),
	}

	from, to := s.parseICS309TimeRange(q.Get("from"), q.Get("to"))
	header.DateFrom = from
	header.DateTo = to

	if netID := q.Get("netId"); netID != "" && s.netMgr != nil {
		if n, ok := s.netMgr.GetNet(netID); ok {
			if header.IncidentName == "" {
				header.IncidentName = n.Name
			}
			if header.StationID == "" {
				header.StationID = n.NCSCallsign
			}
			if n.OpenedAt != nil && q.Get("from") == "" {
				header.DateFrom = *n.OpenedAt
			}
			if n.ClosedAt != nil && q.Get("to") == "" {
				header.DateTo = *n.ClosedAt
			}
		}
	}

	rows := s.buildICS309Rows(header.DateFrom, header.DateTo, q.Get("method"))

	report := ics309.Report{Header: header, Rows: rows}

	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", "attachment; filename=ics309.csv")
	ics309.ExportCSV(w, report)
}

func (s *Server) parseICS309TimeRange(fromStr, toStr string) (time.Time, time.Time) {
	now := time.Now()
	from := now.Add(-24 * time.Hour)
	to := now

	if fromStr != "" {
		if t, err := time.Parse(time.RFC3339, fromStr); err == nil {
			from = t
		}
	}
	if toStr != "" {
		if t, err := time.Parse(time.RFC3339, toStr); err == nil {
			to = t
		}
	}
	return from, to
}

// --- Tile cache handlers ---

func (s *Server) handleTileProxy(w http.ResponseWriter, r *http.Request) {
	z, _ := strconv.Atoi(chi.URLParam(r, "z"))
	x, _ := strconv.Atoi(chi.URLParam(r, "x"))
	y := chi.URLParam(r, "y")
	// Strip .png extension if present
	y = strings.TrimSuffix(y, ".png")
	yInt, _ := strconv.Atoi(y)

	data, err := s.tileCache.Get(r.Context(), z, x, yInt)
	if err != nil {
		http.Error(w, "tile fetch failed", http.StatusBadGateway)
		return
	}

	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Write(data)
}

func (s *Server) handleTileCacheStatus(w http.ResponseWriter, _ *http.Request) {
	if s.tileCache == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled":   false,
			"tileCount": 0,
			"diskUsage": 0,
		})
		return
	}

	status, err := s.tileCache.Status()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":   true,
		"tileCount": status.TileCount,
		"diskUsage": status.DiskUsage,
		"maxZoom":   s.tileCache.MaxZoom(),
	})
}

func (s *Server) handleTilePreload(w http.ResponseWriter, r *http.Request) {
	if s.tileCache == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "tile cache not available"})
		return
	}

	var req struct {
		South   float64 `json:"south"`
		West    float64 `json:"west"`
		North   float64 `json:"north"`
		East    float64 `json:"east"`
		ZoomMin int     `json:"zoomMin"`
		ZoomMax int     `json:"zoomMax"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	if req.ZoomMax > s.tileCache.MaxZoom() {
		req.ZoomMax = s.tileCache.MaxZoom()
	}

	tiles := tilecache.TilesForBounds(req.South, req.West, req.North, req.East, req.ZoomMin, req.ZoomMax)

	// Run preload in background with detached context (request context cancels on response)
	go s.tileCache.Preload(context.Background(), tiles)

	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "started",
		"tileCount": len(tiles),
	})
}

func (s *Server) handleTileEstimate(w http.ResponseWriter, r *http.Request) {
	if s.tileCache == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "tile cache not available"})
		return
	}

	var req struct {
		South   float64 `json:"south"`
		West    float64 `json:"west"`
		North   float64 `json:"north"`
		East    float64 `json:"east"`
		ZoomMin int     `json:"zoomMin"`
		ZoomMax int     `json:"zoomMax"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	if req.ZoomMax > s.tileCache.MaxZoom() {
		req.ZoomMax = s.tileCache.MaxZoom()
	}

	count := tilecache.EstimateTileCount(req.South, req.West, req.North, req.East, req.ZoomMin, req.ZoomMax)

	writeJSON(w, http.StatusOK, map[string]int{"tileCount": count})
}

// --- Net Control handlers ---

func (s *Server) handleGetNets(w http.ResponseWriter, _ *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	writeJSON(w, http.StatusOK, s.netMgr.GetNets())
}

func (s *Server) handleGetNet(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}

	id := chi.URLParam(r, "id")
	n, ok := s.netMgr.GetNet(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "net not found"})
		return
	}

	var netAnns []store.Annotation
	if s.annMgr != nil {
		netAnns = s.annMgr.AllForNet(id)
	}
	if netAnns == nil {
		netAnns = []store.Annotation{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"net":         n,
		"checkIns":    s.netMgr.GetCheckIns(id),
		"missions":    s.netMgr.GetMissions(id),
		"annotations": netAnns,
	})
}

func (s *Server) handleCreateNet(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}

	var req store.Net
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	// Set NCS from session user if not provided.
	if user, ok := UserFromContext(r.Context()); ok && req.NCSUserID == "" {
		req.NCSUserID = user.ID
		if req.NCSCallsign == "" {
			req.NCSCallsign = user.Callsign
		}
	}

	n, err := s.netMgr.CreateNet(req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusCreated, n)
}

func (s *Server) handleOpenNet(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}

	id := chi.URLParam(r, "id")
	// Opening a fresh net is ordinary operator work. Re-opening a net that was
	// closed is not: OpenNet now clears ClosedAt, so without this an operator
	// refused by the end-net gate could simply re-open what the NCS just ended.
	if n, ok := s.netMgr.GetNet(id); ok && n.Status == "closed" {
		if !s.allowNetControlAction(w, r, id, "re-open this net") {
			return
		}
	}
	if err := s.netMgr.OpenNet(id); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	n, _ := s.netMgr.GetNet(id)
	writeJSON(w, http.StatusOK, n)
}

// allowNetControlAction guards the actions that belong to whoever is running
// the net — ending it, handing it over, and re-opening a closed one. It writes
// a 403 and returns false when the caller may not proceed.
//
// Ownership here is deliberately weaker than it looks, because this app has no
// durable user identity: session.MemoryManager mints a fresh UUID on every
// login, including the saved-token reconnect path, while Net.NCSUserID is
// persisted in SQLite. A plain `n.NCSUserID != user.ID` check therefore locks
// the genuine NCS out of their own net after any restart, session timeout or
// re-login — the exact operator it is meant to protect, at the worst moment.
//
// So the gate only bites while the recorded NCS is actually still connected. If
// that session is gone the net is orphaned and any operator may act, which is
// what an incident needs: someone has to be able to close a net whose NCS went
// off the air. Admins always pass.
func (s *Server) allowNetControlAction(w http.ResponseWriter, r *http.Request, netID, action string) bool {
	n, ok := s.netMgr.GetNet(netID)
	if !ok {
		return true // let the handler produce its own not-found error
	}
	user, authed := UserFromContext(r.Context())
	if !authed {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "authentication required"})
		return false
	}
	if session.RoleLevel(user.Role) >= session.RoleLevel(session.RoleAdmin) {
		return true
	}
	if n.NCSUserID == "" || n.NCSUserID == user.ID {
		return true
	}
	// Recorded NCS, but are they still here?
	if s.sessions != nil {
		if _, live := s.sessions.GetByID(n.NCSUserID); !live {
			return true
		}
	}
	ncs := n.NCSCallsign
	if ncs == "" {
		ncs = "net control"
	}
	writeJSON(w, http.StatusForbidden, map[string]string{
		"error": fmt.Sprintf("only %s (net control) or an admin can %s", ncs, action),
	})
	return false
}

func (s *Server) handleCloseNet(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}

	id := chi.URLParam(r, "id")

	if !s.allowNetControlAction(w, r, id, "end this net") {
		return
	}

	// A bike-ride net's close-out checklist (WP5) must be complete before
	// this general-purpose route closes it too — otherwise a frontend that
	// still calls the old route silently bypasses it. Force-closing an
	// incomplete checklist stays the dedicated POST /ride/closeout route's
	// job; this route just refuses when the ride net isn't ready.
	if ready, applicable := s.rideCloseoutGate(id); applicable && !ready {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":    "close-out checklist incomplete",
			"closeout": s.recMgr.Closeout(id),
		})
		return
	}

	n, summary, err := s.netMgr.CloseNet(id)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"net": n, "summary": summary})
}

func (s *Server) handleTransferNCS(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}

	id := chi.URLParam(r, "id")
	var req struct {
		Callsign string `json:"callsign"`
		UserID   string `json:"userId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	// Handing the net over is itself an NCS action. Without this the end-net
	// gate would be advisory: any operator could transfer NCS to themselves in
	// one call and then close the net.
	if !s.allowNetControlAction(w, r, id, "hand over net control") {
		return
	}

	// Captured before the transfer mutates the net, for the shift-relief
	// hand-off record (WP5) below.
	oldCallsign := ""
	if before, ok := s.netMgr.GetNet(id); ok {
		oldCallsign = before.NCSCallsign
	}

	if err := s.netMgr.TransferNCS(id, req.Callsign, req.UserID); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	// Freezes the outgoing NCS's briefing and carries every open hand-off
	// item forward to the incoming one (governing brief: "any pending
	// activity ... and who gets the reply").
	if s.recMgr != nil {
		s.recMgr.RecordNCSTransfer(id, oldCallsign, req.Callsign)
	}

	n, _ := s.netMgr.GetNet(id)
	writeJSON(w, http.StatusOK, n)
}

func (s *Server) handleSetOpsView(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}

	id := chi.URLParam(r, "id")
	var req struct {
		Lat  float64 `json:"lat"`
		Lon  float64 `json:"lon"`
		Zoom float64 `json:"zoom"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	if err := s.netMgr.SetOpsView(id, req.Lat, req.Lon, req.Zoom); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	n, _ := s.netMgr.GetNet(id)
	writeJSON(w, http.StatusOK, n)
}

func (s *Server) handlePinStation(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}

	id := chi.URLParam(r, "id")
	callsign := chi.URLParam(r, "callsign")

	n, err := s.netMgr.PinStation(id, callsign)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, n)
}

func (s *Server) handleUnpinStation(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}

	id := chi.URLParam(r, "id")
	callsign := chi.URLParam(r, "callsign")

	n, err := s.netMgr.UnpinStation(id, callsign)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, n)
}

func (s *Server) handleReorderPins(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}

	id := chi.URLParam(r, "id")
	var req struct {
		Callsigns []string `json:"callsigns"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	n, err := s.netMgr.ReorderPins(id, req.Callsigns)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, n)
}

func (s *Server) handleCheckIn(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}

	id := chi.URLParam(r, "id")
	var req struct {
		Callsign string `json:"callsign"`
		Traffic  string `json:"traffic"`
		Category string `json:"category"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	ci, err := s.netMgr.CheckIn(id, req.Callsign, req.Traffic, req.Category)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusCreated, ci)
}

func (s *Server) handleUpdateCheckIn(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}

	id := chi.URLParam(r, "id")
	ciId := chi.URLParam(r, "ciId")

	// Get the existing check-in.
	existing := findCheckIn(s.netMgr.GetCheckIns(id), ciId)
	if existing == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "check-in not found"})
		return
	}

	updated := *existing
	if err := json.NewDecoder(r.Body).Decode(&updated); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	updated.ID = ciId
	updated.NetID = id

	ci, err := s.netMgr.UpdateCheckIn(updated)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, ci)
}

func (s *Server) handleCheckOut(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}

	id := chi.URLParam(r, "id")
	ciId := chi.URLParam(r, "ciId")

	if err := s.netMgr.CheckOut(id, ciId); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "checked out"})
}

// handleReCheckIn is POST /nets/{id}/checkin/{ciId}/recheckin (Operator+):
// check a checked-out station back in as a new check-in that keeps its
// tactical call, operator name and category. 201 with the new check-in;
// 409 while it is still checked in or already back; 404 unknown.
func (s *Server) handleReCheckIn(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}
	ci, err := s.netMgr.ReCheckIn(chi.URLParam(r, "id"), chi.URLParam(r, "ciId"))
	switch {
	case err == nil:
		writeJSON(w, http.StatusCreated, ci)
	case errors.Is(err, netcontrol.ErrNotCheckedOut):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "This station is still checked in."})
	case errors.Is(err, netcontrol.ErrAlreadyCheckedIn):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "This station is already checked back in."})
	case errors.Is(err, netcontrol.ErrCheckInNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "check-in not found"})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
}

// createMissionRequest is the POST /nets/{id}/missions body: the mission
// fields inline, plus the check-in IDs to assign as part of the same
// operation. Keeping it here leaves store.NetMission a pure persistence type.
type createMissionRequest struct {
	store.NetMission
	AssigneeIDs []string `json:"assigneeIds"`
}

// createMissionResponse returns the created mission alongside the operators
// actually assigned and the assignee tokens that did not match the roster.
type createMissionResponse struct {
	store.NetMission
	AssignedOperators []store.NetCheckIn `json:"assignedOperators"`
	SkippedAssignees  []string           `json:"skippedAssignees"`
}

func (s *Server) handleCreateMission(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}

	id := chi.URLParam(r, "id")
	var req createMissionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	req.NetID = id

	mission, assigned, skipped, err := s.netMgr.CreateMissionWithAssignees(req.NetMission, req.AssigneeIDs)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if assigned == nil {
		assigned = []store.NetCheckIn{}
	}
	if skipped == nil {
		skipped = []string{}
	}

	writeJSON(w, http.StatusCreated, createMissionResponse{
		NetMission:        *mission,
		AssignedOperators: assigned,
		SkippedAssignees:  skipped,
	})
}

func (s *Server) handleUpdateMission(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}

	id := chi.URLParam(r, "id")
	mId := chi.URLParam(r, "mId")

	// Get the existing mission.
	existing := findMission(s.netMgr.GetMissions(id), mId)
	if existing == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "mission not found"})
		return
	}

	updated := *existing
	if err := json.NewDecoder(r.Body).Decode(&updated); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	updated.ID = mId
	updated.NetID = id
	updated.AssignedTo = "" // deprecated: never persisted

	res, err := s.netMgr.UpdateMissionWithResult(updated)
	if err != nil {
		code := http.StatusInternalServerError
		switch {
		case errors.Is(err, netcontrol.ErrInvalidMissionStatus), errors.Is(err, netcontrol.ErrInvalidMission):
			code = http.StatusBadRequest
		case errors.Is(err, netcontrol.ErrMissionNotFound):
			code = http.StatusNotFound
		}
		writeJSON(w, code, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, updateMissionResponse{
		NetMission:    res.Mission,
		Released:      res.Released,
		ReleasedCount: freedCount(res.Released),
	})
}

// freedCount is how many of the stations a close took off a mission went
// back to Available: the "3 stations released" in the client's toast. One
// still busy on another mission, or Standing by / Missing, is in Released
// (so the undo can restore it) but was not freed.
func freedCount(released []netcontrol.ReleasedStation) int {
	n := 0
	for _, r := range released {
		if r.Status == netcontrol.OpAvailable {
			n++
		}
	}
	return n
}

// updateMissionResponse is the mission as stored plus the stations a close
// took off it (empty unless this update closed it), so the client can offer
// an exact undo, and how many of them went back to Available ("3 stations
// released").
type updateMissionResponse struct {
	store.NetMission
	Released      []netcontrol.ReleasedStation `json:"released"`
	ReleasedCount int                          `json:"releasedCount"`
}

// assignErrorStatus maps an assignment error to its HTTP status: 409 for a
// closed mission (reopen it first), 400 otherwise.
func assignErrorStatus(err error) int {
	if errors.Is(err, netcontrol.ErrMissionClosed) {
		return http.StatusConflict
	}
	return http.StatusBadRequest
}

func (s *Server) handleAddNetNote(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}

	id := chi.URLParam(r, "id")
	var req store.NetNote
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	req.NetID = id

	if user, ok := UserFromContext(r.Context()); ok {
		req.AuthorID = user.ID
		req.AuthorName = user.Name
	}

	note, err := s.netMgr.AddNote(req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusCreated, note)
}

func (s *Server) handleGetNetEvents(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}

	id := chi.URLParam(r, "id")
	events, err := s.netMgr.GetEvents(id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, events)
}

func (s *Server) handleGetNetNotes(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}

	id := chi.URLParam(r, "id")
	notes, err := s.netMgr.GetNotes(id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, notes)
}

func (s *Server) handleToggleNotePin(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}

	netID := chi.URLParam(r, "id")
	noteID := chi.URLParam(r, "noteId")

	updated, err := s.netMgr.ToggleNotePin(netID, noteID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, updated)
}

// handleStartRollCall is POST /nets/{id}/rollcall (Operator+), body
// optional {"force": true}: open a roll call that awaits every station on
// the roster. 200 with the net; 409 {"code":"rollcall_open"} while one is
// already open, unless forced (the open one is closed first and its misses
// counted); 409 when the net is not open; 404 unknown net.
func (s *Server) handleStartRollCall(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}
	id := chi.URLParam(r, "id")
	if _, ok := s.netMgr.GetNet(id); !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "net not found"})
		return
	}
	var req struct {
		Force bool `json:"force"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
			return
		}
	}
	n, err := s.netMgr.StartRollCall(id, req.Force)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, n)
	case errors.Is(err, netcontrol.ErrRollCallOpen):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "A roll call is already open.", "code": "rollcall_open"})
	case errors.Is(err, netcontrol.ErrNetClosed):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "The net is not open."})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
}

// handleCloseRollCall is POST /nets/{id}/rollcall/close (Operator+): end
// the open roll call; every station still awaited counts one miss. 200 with
// the net; 409 when none is open; 404 unknown net.
func (s *Server) handleCloseRollCall(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}
	id := chi.URLParam(r, "id")
	if _, ok := s.netMgr.GetNet(id); !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "net not found"})
		return
	}
	n, err := s.netMgr.CloseRollCall(id)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, n)
	case errors.Is(err, netcontrol.ErrNoRollCall):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "No roll call is open.", "code": "no_rollcall"})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
}

// handleRecordRollCallResponse is POST /nets/{id}/rollcall/{ciId}
// (Operator+): the station answered. 404 for an unknown check-in.
func (s *Server) handleRecordRollCallResponse(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}

	id := chi.URLParam(r, "id")
	ciId := chi.URLParam(r, "ciId")

	err := s.netMgr.RecordRollCallResponse(id, ciId)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]string{"status": "response recorded"})
	case errors.Is(err, netcontrol.ErrCheckInNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "check-in not found"})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
}

func (s *Server) handleSearchOperators(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}

	q := r.URL.Query().Get("q")
	results := s.netMgr.SearchOperators(q)
	if results == nil {
		results = []station.Station{}
	}
	writeJSON(w, http.StatusOK, results)
}

// handleAssignMissionOperator is the mission-scoped mirror of
// handleAssignMission — same manager call, addressed from the mission.
func (s *Server) handleAssignMissionOperator(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}

	ci, err := s.netMgr.AssignMission(chi.URLParam(r, "id"), chi.URLParam(r, "ciId"), chi.URLParam(r, "mId"))
	if err != nil {
		writeJSON(w, assignErrorStatus(err), map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, ci)
}

// handleUnassignMissionOperator removes exactly one mission assignment; the
// "unassign all" case stays on the check-in-scoped route.
func (s *Server) handleUnassignMissionOperator(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}

	ci, err := s.netMgr.UnassignMission(chi.URLParam(r, "id"), chi.URLParam(r, "ciId"), chi.URLParam(r, "mId"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, ci)
}

func (s *Server) handleAssignMission(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}

	id := chi.URLParam(r, "id")
	ciId := chi.URLParam(r, "ciId")

	var req struct {
		MissionID string `json:"missionId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	ci, err := s.netMgr.AssignMission(id, ciId, req.MissionID)
	if err != nil {
		writeJSON(w, assignErrorStatus(err), map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, ci)
}

func (s *Server) handleUnassignMission(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}

	id := chi.URLParam(r, "id")
	ciId := chi.URLParam(r, "ciId")

	// Check for missionId in query param or body.
	missionID := r.URL.Query().Get("missionId")
	if missionID == "" {
		var req struct {
			MissionID string `json:"missionId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err == nil && req.MissionID != "" {
			missionID = req.MissionID
		}
	}

	var ci *store.NetCheckIn
	var err error
	if missionID != "" {
		ci, err = s.netMgr.UnassignMission(id, ciId, missionID)
	} else {
		ci, err = s.netMgr.UnassignAllMissions(id, ciId)
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, ci)
}

func (s *Server) handleAddTrackedStation(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}

	id := chi.URLParam(r, "id")
	ciId := chi.URLParam(r, "ciId")

	var req struct {
		Callsign string `json:"callsign"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	ci, err := s.netMgr.AddTrackedStation(id, ciId, req.Callsign)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, ci)
}

func (s *Server) handleRemoveTrackedStation(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "net control not available"})
		return
	}

	id := chi.URLParam(r, "id")
	ciId := chi.URLParam(r, "ciId")
	callsign := chi.URLParam(r, "callsign")

	ci, err := s.netMgr.RemoveTrackedStation(id, ciId, callsign)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, ci)
}

func (s *Server) handleGetNetAnnotations(w http.ResponseWriter, r *http.Request) {
	if s.annMgr == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}

	id := chi.URLParam(r, "id")
	anns := s.annMgr.AllForNet(id)
	if anns == nil {
		anns = []store.Annotation{}
	}
	writeJSON(w, http.StatusOK, anns)
}

// validBatchID constrains client-supplied batch ids (template apply).
var validBatchID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// maxBatchLabelRunes clamps a batch label to a sane display length.
const maxBatchLabelRunes = 120

func clampBatchLabel(s string) string {
	r := []rune(s)
	if len(r) > maxBatchLabelRunes {
		return string(r[:maxBatchLabelRunes])
	}
	return s
}

// parseImportUpload reads the multipart upload and returns the parsed items,
// the source label (the uploaded filename) and the optional existing batch id.
// It writes the error response itself and returns ok=false on failure.
func (s *Server) parseImportUpload(w http.ResponseWriter, r *http.Request) (items []annotation.ImportItem, sourceLabel, batchID string, ok bool) {
	if err := r.ParseMultipartForm(10 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid multipart form"})
		return nil, "", "", false
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "file is required"})
		return nil, "", "", false
	}
	defer file.Close()

	filename := strings.ToLower(header.Filename)
	switch {
	case strings.HasSuffix(filename, ".gpx"):
		items, err = annotation.ParseGPXWaypoints(file)
	case strings.HasSuffix(filename, ".kml"):
		items, err = annotation.ParseKMLPlacemarks(file)
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported file type, use .gpx or .kml"})
		return nil, "", "", false
	}

	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return nil, "", "", false
	}
	if len(items) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no waypoints or routes found in file"})
		return nil, "", "", false
	}

	return items, filepath.Base(header.Filename), r.FormValue("batchId"), true
}

// writeImportError maps ImportAnnotations errors onto status codes.
func writeImportError(w http.ResponseWriter, err error) {
	var notFound *annotation.ErrBatchNotFound
	switch {
	case errors.As(err, &notFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.Is(err, annotation.ErrNoItems):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no waypoints or routes found in file"})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}
}

func (s *Server) logBatchActivity(r *http.Request, action activity.Action, target, details string) {
	if s.actLogger == nil {
		return
	}
	user, _ := UserFromContext(r.Context())
	s.actLogger.Log(activity.Entry{
		Timestamp: time.Now(),
		UserID:    user.ID,
		UserName:  user.Name,
		Action:    action,
		Target:    target,
		Details:   details,
	})
}

func (s *Server) handleImportNetAnnotations(w http.ResponseWriter, r *http.Request) {
	if s.annMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "annotation manager not available"})
		return
	}

	id := chi.URLParam(r, "id")

	items, sourceLabel, batchID, ok := s.parseImportUpload(w, r)
	if !ok {
		return
	}

	res, err := s.annMgr.ImportAnnotations(id, sourceLabel, batchID, items)
	if err != nil {
		writeImportError(w, err)
		return
	}

	writeJSON(w, http.StatusCreated, res)
	s.logBatchActivity(r, activity.ActionAnnotationsImported, res.BatchLabel, fmt.Sprintf("%d items", res.Count))
}

func (s *Server) handleImportAnnotations(w http.ResponseWriter, r *http.Request) {
	if s.annMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "annotation manager not available"})
		return
	}

	items, sourceLabel, batchID, ok := s.parseImportUpload(w, r)
	if !ok {
		return
	}

	res, err := s.annMgr.ImportAnnotations("", sourceLabel, batchID, items)
	if err != nil {
		writeImportError(w, err)
		return
	}

	writeJSON(w, http.StatusCreated, res)
	s.logBatchActivity(r, activity.ActionAnnotationsImported, res.BatchLabel, fmt.Sprintf("%d items", res.Count))
}

func (s *Server) handleCopyNetAnnotations(w http.ResponseWriter, r *http.Request) {
	if s.annMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "annotation manager not available"})
		return
	}

	id := chi.URLParam(r, "id")
	sourceNetId := chi.URLParam(r, "sourceNetId")

	sourceName := "another net"
	if s.netMgr != nil {
		if net, ok := s.netMgr.GetNet(sourceNetId); ok && net.Name != "" {
			sourceName = net.Name
		}
	}

	res, err := s.annMgr.CopyAnnotationsFromNet(sourceNetId, id, sourceName)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusCreated, res)
	s.logBatchActivity(r, activity.ActionAnnotationsImported, res.BatchLabel, fmt.Sprintf("%d items", res.Count))
}

// --- Imported annotation sets: bulk delete, undo, rename ---

type bulkDeleteRequest struct {
	BatchID              string   `json:"batchId"`
	IDs                  []string `json:"ids"`
	IncludeMissionLinked bool     `json:"includeMissionLinked"`
	StopTransmit         bool     `json:"stopTransmit"`
}

const maxBulkDeleteIDs = 500

func (s *Server) handleBulkDeleteAnnotations(w http.ResponseWriter, r *http.Request) {
	if s.annMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "annotations not available"})
		return
	}

	var req bulkDeleteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	byBatch := strings.TrimSpace(req.BatchID) != ""
	byIDs := len(req.IDs) > 0
	if byBatch == byIDs {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "provide exactly one of batchId or ids"})
		return
	}
	if len(req.IDs) > maxBulkDeleteIDs {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "too many ids (max 500)"})
		return
	}

	// Killing live APRS objects is an operator action even though ordinary
	// deletes are open to plotters.
	if req.StopTransmit {
		user, ok := UserFromContext(r.Context())
		if !ok || session.RoleLevel(user.Role) < session.RoleLevel(session.RoleOperator) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "operator role required to stop APRS transmission"})
			return
		}
	}

	var res annotation.DeleteResult
	var err error
	if byBatch {
		res, err = s.annMgr.DeleteBatch(strings.TrimSpace(req.BatchID), req.IncludeMissionLinked, req.StopTransmit)
	} else {
		res, err = s.annMgr.DeleteMany(req.IDs, req.IncludeMissionLinked, req.StopTransmit)
	}

	if err != nil {
		var notFound *annotation.ErrBatchNotFound
		var transmitting *annotation.ErrTransmittingMembers
		var killFailed *annotation.ErrKillFailed
		switch {
		case errors.As(err, &notFound):
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		case errors.As(err, &transmitting):
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":        "annotations are transmitting as APRS objects",
				"transmitting": s.transmittingSummary(transmitting.IDs),
			})
		case errors.As(err, &killFailed):
			writeJSON(w, http.StatusBadGateway, map[string]any{
				"error":        "failed to kill APRS object",
				"annotationId": killFailed.AnnotationID,
			})
		default:
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		}
		return
	}

	writeJSON(w, http.StatusOK, res)

	target := res.BatchLabel
	if target == "" {
		target = "selection"
	}
	details := fmt.Sprintf("removed %d items", res.DeletedCount)
	if n := len(res.SkippedMissionLinked); n > 0 {
		details += fmt.Sprintf("; %d kept (mission-linked)", n)
	}
	if res.KilledObjects > 0 {
		details += fmt.Sprintf("; %d APRS objects killed", res.KilledObjects)
	}
	s.logBatchActivity(r, activity.ActionAnnotationsBatchDeleted, target, details)
}

// transmittingSummary maps transmitting annotation ids to {id,label} pairs.
func (s *Server) transmittingSummary(ids []string) []map[string]string {
	out := make([]map[string]string, 0, len(ids))
	for _, id := range ids {
		label := id
		if ann, ok := s.annMgr.Get(id); ok {
			label = ann.Label
		}
		out = append(out, map[string]string{"id": id, "label": label})
	}
	return out
}

func (s *Server) handleUndoDeleteAnnotations(w http.ResponseWriter, r *http.Request) {
	if s.annMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "annotations not available"})
		return
	}

	var req struct {
		UndoToken string `json:"undoToken"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if strings.TrimSpace(req.UndoToken) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "undoToken is required"})
		return
	}

	res, err := s.annMgr.UndoDelete(strings.TrimSpace(req.UndoToken))
	if err != nil {
		if errors.Is(err, annotation.ErrUndoExpired) {
			writeJSON(w, http.StatusGone, map[string]string{"error": "undo window expired"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, res)
	s.logBatchActivity(r, activity.ActionAnnotationsBatchRestored, res.BatchLabel, fmt.Sprintf("%d items restored", res.Count))
}

func (s *Server) handleRenameAnnotationBatch(w http.ResponseWriter, r *http.Request) {
	if s.annMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "annotations not available"})
		return
	}

	var req struct {
		BatchID    string `json:"batchId"`
		BatchLabel string `json:"batchLabel"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if strings.TrimSpace(req.BatchID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "batchId is required"})
		return
	}
	label := strings.TrimSpace(req.BatchLabel)
	if label == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "batchLabel is required"})
		return
	}
	if len([]rune(label)) > maxBatchLabelRunes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "batchLabel too long"})
		return
	}

	updated, err := s.annMgr.RenameBatch(strings.TrimSpace(req.BatchID), label)
	if err != nil {
		var notFound *annotation.ErrBatchNotFound
		if errors.As(err, &notFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"batchId":    strings.TrimSpace(req.BatchID),
		"batchLabel": label,
		"updated":    updated,
	})
}

func (s *Server) handleExportRosterCSV(w http.ResponseWriter, r *http.Request) {
	if s.netMgr == nil {
		http.Error(w, "net control not available", http.StatusServiceUnavailable)
		return
	}

	id := chi.URLParam(r, "id")
	checkIns := s.netMgr.GetCheckIns(id)

	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", "attachment; filename=roster.csv")
	netcontrol.ExportRosterCSV(w, checkIns, s.netMgr.GetMissions(id))
}

func findCheckIn(cis []store.NetCheckIn, id string) *store.NetCheckIn {
	for _, ci := range cis {
		if ci.ID == id {
			return &ci
		}
	}
	return nil
}

func findMission(missions []store.NetMission, id string) *store.NetMission {
	for _, m := range missions {
		if m.ID == id {
			return &m
		}
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// --- Checkpoint Progress Handlers ---

func (s *Server) handleGetCheckpoints(w http.ResponseWriter, r *http.Request) {
	if s.cpMgr == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	netID := chi.URLParam(r, "id")
	checkpoints, err := s.cpMgr.GetCheckpointsForNet(netID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if checkpoints == nil {
		checkpoints = []checkpoint.CheckpointWithPassages{}
	}
	writeJSON(w, http.StatusOK, checkpoints)
}

func (s *Server) handleGetProgress(w http.ResponseWriter, r *http.Request) {
	if s.cpMgr == nil {
		writeJSON(w, http.StatusOK, map[string]any{"netId": chi.URLParam(r, "id"), "checkpoints": []any{}, "elements": []any{}})
		return
	}
	netID := chi.URLParam(r, "id")
	progress, err := s.cpMgr.GetProgress(netID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, progress)
}

func (s *Server) handleUpdateCheckpointMeta(w http.ResponseWriter, r *http.Request) {
	if s.cpMgr == nil {
		http.Error(w, "checkpoint manager not available", http.StatusServiceUnavailable)
		return
	}
	netID := chi.URLParam(r, "id")
	cpID := chi.URLParam(r, "cpId")

	var meta store.CheckpointMeta
	if err := json.NewDecoder(r.Body).Decode(&meta); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	meta.AnnotationID = cpID
	meta.NetID = netID

	result, err := s.cpMgr.SetMeta(meta)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleLogPassage(w http.ResponseWriter, r *http.Request) {
	if s.cpMgr == nil {
		http.Error(w, "checkpoint manager not available", http.StatusServiceUnavailable)
		return
	}
	netID := chi.URLParam(r, "id")
	cpID := chi.URLParam(r, "cpId")

	var passage store.CheckpointPassage
	if err := json.NewDecoder(r.Body).Decode(&passage); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	passage.CheckpointID = cpID
	passage.NetID = netID

	// Populate ReportedBy from session user if available.
	if passage.ReportedBy == "" {
		if user, ok := UserFromContext(r.Context()); ok {
			passage.ReportedBy = user.Name
		}
	}

	result, err := s.cpMgr.LogPassage(passage)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
