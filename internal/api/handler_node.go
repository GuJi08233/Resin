package api

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Resinat/Resin/internal/platform"
	"github.com/Resinat/Resin/internal/service"
)

type nodeListPageResponse struct {
	Items                  []service.NodeSummary `json:"items"`
	Total                  int                   `json:"total"`
	Limit                  int                   `json:"limit"`
	Offset                 int                   `json:"offset"`
	UniqueEgressIPs        int                   `json:"unique_egress_ips"`
	UniqueHealthyEgressIPs int                   `json:"unique_healthy_egress_ips"`
}

// parseOptionalIntQuery parses an optional integer query parameter within
// [minValue, maxValue]. Returns nil when the parameter is absent.
func parseOptionalIntQuery(
	w http.ResponseWriter,
	r *http.Request,
	key string,
	minValue int,
	maxValue int,
) (*int, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return nil, true
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < minValue || value > maxValue {
		writeInvalidArgument(w, fmt.Sprintf("%s: must be an integer between %d and %d", key, minValue, maxValue))
		return nil, false
	}
	return &value, true
}

// parseOptionalNonNegativeIntQuery parses an optional integer query parameter >= 0.
// Returns nil when the parameter is absent.
func parseOptionalNonNegativeIntQuery(
	w http.ResponseWriter,
	r *http.Request,
	key string,
) (*int, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return nil, true
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 0 {
		writeInvalidArgument(w, fmt.Sprintf("%s: must be a non-negative integer", key))
		return nil, false
	}
	return &value, true
}

// parseContinentFilterQuery parses `continent` query parameters (comma-separated
// and/or repeated, supporting optional leading "!" negation).
func parseContinentFilterQuery(w http.ResponseWriter, r *http.Request) ([]string, bool) {
	var rawEntries []string
	for _, raw := range r.URL.Query()["continent"] {
		for _, entry := range strings.Split(raw, ",") {
			entry = strings.TrimSpace(entry)
			if entry == "" {
				continue
			}
			rawEntries = append(rawEntries, entry)
		}
	}
	if len(rawEntries) == 0 {
		return nil, true
	}
	out := make([]string, 0, len(rawEntries))
	seen := make(map[string]bool, len(rawEntries))
	for _, entry := range rawEntries {
		code, exclude, err := platform.ParseContinentFilterEntry(entry)
		if err != nil {
			writeInvalidArgument(w, "continent: "+err.Error())
			return nil, false
		}
		canonical := code
		if exclude {
			canonical = "!" + code
		}
		if seen[canonical] {
			continue
		}
		seen[canonical] = true
		out = append(out, canonical)
	}
	return out, true
}

// parseLatencyFilterQuery builds a latency filter from node list query parameters.
func parseLatencyFilterQuery(w http.ResponseWriter, r *http.Request) (platform.LatencyFilter, bool) {
	minMs, ok := parseOptionalNonNegativeIntQuery(w, r, "min_latency_ms")
	if !ok {
		return platform.LatencyFilter{}, false
	}
	maxMs, ok := parseOptionalNonNegativeIntQuery(w, r, "max_latency_ms")
	if !ok {
		return platform.LatencyFilter{}, false
	}
	if minMs != nil && maxMs != nil && *minMs > *maxMs {
		writeInvalidArgument(w, "min_latency_ms: must be <= max_latency_ms")
		return platform.LatencyFilter{}, false
	}
	return platform.LatencyFilter{
		MinMs: minMs,
		MaxMs: maxMs,
	}, true
}

// parseIPInfoFilterQuery builds an IP profile filter from node list query
// parameters. An empty filter is inactive and matches every node.
func parseIPInfoFilterQuery(w http.ResponseWriter, r *http.Request) (platform.IPInfoFilter, bool) {
	var filter platform.IPInfoFilter

	minScore, ok := parseOptionalIntQuery(w, r, "min_fraud_score", 0, 100)
	if !ok {
		return platform.IPInfoFilter{}, false
	}
	maxScore, ok := parseOptionalIntQuery(w, r, "max_fraud_score", 0, 100)
	if !ok {
		return platform.IPInfoFilter{}, false
	}
	if minScore != nil && maxScore != nil && *minScore > *maxScore {
		writeInvalidArgument(w, "min_fraud_score: must be <= max_fraud_score")
		return platform.IPInfoFilter{}, false
	}
	filter.MinFraudScore = minScore
	filter.MaxFraudScore = maxScore

	if raw := strings.TrimSpace(r.URL.Query().Get("ip_type")); raw != "" {
		usage := platform.IPUsage(strings.ToLower(raw))
		switch usage {
		case platform.IPUsageAny:
		case platform.IPUsageResidential, platform.IPUsageHosting:
			filter.IPType = usage
		default:
			writeInvalidArgument(w, "ip_type: must be any, residential, or hosting")
			return platform.IPInfoFilter{}, false
		}
	}

	if raw := strings.TrimSpace(r.URL.Query().Get("native")); raw != "" {
		native := platform.IPNative(strings.ToLower(raw))
		switch native {
		case platform.IPNativeAny:
		case platform.IPNativeNative, platform.IPNativeBroadcast:
			filter.Native = native
		default:
			writeInvalidArgument(w, "native: must be any, native, or broadcast")
			return platform.IPInfoFilter{}, false
		}
	}

	// `asn` accepts a comma-separated list and may be repeated. Entries may
	// carry an optional "AS" prefix; a leading "!" excludes the ASN.
	for _, raw := range r.URL.Query()["asn"] {
		for _, entry := range strings.Split(raw, ",") {
			entry = strings.TrimSpace(entry)
			if entry == "" {
				continue
			}
			asn, exclude, err := platform.ParseASNFilterEntry(entry)
			if err != nil {
				writeInvalidArgument(w, "asn: "+err.Error())
				return platform.IPInfoFilter{}, false
			}
			if exclude {
				filter.ASNExcludes = append(filter.ASNExcludes, asn)
				continue
			}
			filter.ASNIncludes = append(filter.ASNIncludes, asn)
		}
	}

	return filter, true
}

// HandleListNodes returns a handler for GET /api/v1/nodes.
func HandleListNodes(cp *service.ControlPlaneService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		filters := service.NodeFilters{}

		platformID, ok := parseOptionalUUIDQuery(w, r, "platform_id", "platform_id")
		if !ok {
			return
		}
		filters.PlatformID = platformID

		subscriptionID, ok := parseOptionalSubscriptionIDQuery(w, r)
		if !ok {
			return
		}
		filters.SubscriptionID = subscriptionID

		if v := q.Get("region"); v != "" {
			filters.Region = &v
		}
		continentFilters, ok := parseContinentFilterQuery(w, r)
		if !ok {
			return
		}
		filters.ContinentFilters = continentFilters
		if v := q.Get("egress_ip"); v != "" {
			filters.EgressIP = &v
		}
		if v := strings.TrimSpace(q.Get("tag_keyword")); v != "" {
			filters.TagKeyword = &v
		}

		circuitOpen, ok := parseBoolQueryOrWriteInvalid(w, r, "circuit_open")
		if !ok {
			return
		}
		filters.CircuitOpen = circuitOpen

		hasOutbound, ok := parseBoolQueryOrWriteInvalid(w, r, "has_outbound")
		if !ok {
			return
		}
		filters.HasOutbound = hasOutbound

		enabled, ok := parseBoolQueryOrWriteInvalid(w, r, "enabled")
		if !ok {
			return
		}
		filters.Enabled = enabled

		if v := q.Get("probed_since"); v != "" {
			t, err := time.Parse(time.RFC3339Nano, v)
			if err != nil {
				writeInvalidArgument(w, "probed_since: invalid RFC3339 timestamp")
				return
			}
			filters.ProbedSince = &t
		}

		ipInfoFilters, ok := parseIPInfoFilterQuery(w, r)
		if !ok {
			return
		}
		filters.IPInfoFilters = ipInfoFilters

		hasIPInfo, ok := parseBoolQueryOrWriteInvalid(w, r, "has_ipinfo")
		if !ok {
			return
		}
		filters.HasIPInfo = hasIPInfo

		latencyFilters, ok := parseLatencyFilterQuery(w, r)
		if !ok {
			return
		}
		filters.LatencyFilters = latencyFilters

		hasLatency, ok := parseBoolQueryOrWriteInvalid(w, r, "has_latency")
		if !ok {
			return
		}
		filters.HasLatency = hasLatency

		sorting, ok := parseSortingOrWriteInvalid(w, r, []string{"tag", "created_at", "failure_count", "region", "fraud_score", "latency"}, "tag", "asc")
		if !ok {
			return
		}

		pg, ok := parsePaginationOrWriteInvalid(w, r)
		if !ok {
			return
		}
		page, err := cp.ListNodesPage(filters, sorting.SortBy, sorting.SortOrder == "desc", pg.Offset, pg.Limit)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		WriteJSON(w, http.StatusOK, nodeListPageResponse{
			Items:                  page.Items,
			Total:                  page.Total,
			Limit:                  pg.Limit,
			Offset:                 pg.Offset,
			UniqueEgressIPs:        page.UniqueEgressIPs,
			UniqueHealthyEgressIPs: page.UniqueHealthyEgressIPs,
		})
	}
}

// HandleGetNode returns a handler for GET /api/v1/nodes/{hash}.
func HandleGetNode(cp *service.ControlPlaneService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hash := PathParam(r, "hash")
		n, err := cp.GetNode(hash)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		WriteJSON(w, http.StatusOK, n)
	}
}

// HandleExportNode returns a handler for GET /api/v1/nodes/{hash}/export.
func HandleExportNode(cp *service.ControlPlaneService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hash := PathParam(r, "hash")
		exported, err := cp.ExportNode(hash)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		WriteJSON(w, http.StatusOK, exported)
	}
}

// HandleProbeEgress returns a handler for POST /api/v1/nodes/{hash}/actions/probe-egress.
func HandleProbeEgress(cp *service.ControlPlaneService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hash := PathParam(r, "hash")
		result, err := cp.ProbeEgress(hash)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		WriteJSON(w, http.StatusOK, result)
	}
}

// HandleProbeIPInfo returns a handler for POST /api/v1/nodes/{hash}/actions/probe-ipinfo.
func HandleProbeIPInfo(cp *service.ControlPlaneService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hash := PathParam(r, "hash")
		result, err := cp.ProbeIPInfo(hash)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		WriteJSON(w, http.StatusOK, result)
	}
}

// HandleProbeLatency returns a handler for POST /api/v1/nodes/{hash}/actions/probe-latency.
func HandleProbeLatency(cp *service.ControlPlaneService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hash := PathParam(r, "hash")
		result, err := cp.ProbeLatency(hash)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		WriteJSON(w, http.StatusOK, result)
	}
}
