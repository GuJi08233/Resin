import { apiRequest } from "../../lib/api-client";
import type {
  EgressProbeResult,
  LatencyProbeResult,
  NodeExport,
  NodeIPInfo,
  NodeListQuery,
  NodeSummary,
  PageResponse,
} from "./types";

const basePath = "/api/v1/nodes";

type ApiNodeSummary = Omit<NodeSummary, "tags" | "parent_hash" | "warp_family" | "ipinfo"> & {
  parent_hash?: string | null;
  warp_family?: string | null;
  tags?: NodeSummary["tags"] | null;
  enabled?: boolean | null;
  display_tag?: string | null;
  last_error?: string | null;
  circuit_open_since?: string | null;
  egress_ip?: string | null;
  ipinfo?: NodeIPInfo | null;
  last_ipinfo_probe_attempt?: string | null;
  reference_latency_ms?: number | null;
  region?: string | null;
  last_egress_update?: string | null;
  last_latency_probe_attempt?: string | null;
  last_authority_latency_probe_attempt?: string | null;
  last_egress_update_attempt?: string | null;
};

function normalizeNode(raw: ApiNodeSummary): NodeSummary {
  const { reference_latency_ms, ...rest } = raw;
  const normalized: NodeSummary = {
    ...rest,
    parent_hash: raw.parent_hash || "",
    warp_family: raw.warp_family === "ipv4" || raw.warp_family === "ipv6" ? raw.warp_family : undefined,
    enabled: raw.enabled !== false,
    display_tag: raw.display_tag || "",
    tags: Array.isArray(raw.tags) ? raw.tags : [],
    last_error: raw.last_error || "",
    circuit_open_since: raw.circuit_open_since || "",
    egress_ip: raw.egress_ip || "",
    region: raw.region || "",
    last_egress_update: raw.last_egress_update || "",
    last_latency_probe_attempt: raw.last_latency_probe_attempt || "",
    last_authority_latency_probe_attempt: raw.last_authority_latency_probe_attempt || "",
    last_egress_update_attempt: raw.last_egress_update_attempt || "",
    ipinfo: raw.ipinfo || undefined,
    last_ipinfo_probe_attempt: raw.last_ipinfo_probe_attempt || "",
  };

  // Backend uses `omitempty`; field missing means "no reference latency".
  if (typeof reference_latency_ms === "number") {
    normalized.reference_latency_ms = reference_latency_ms;
  }

  return normalized;
}

export async function listNodes(filters: NodeListQuery): Promise<PageResponse<NodeSummary>> {
  const query = new URLSearchParams({
    limit: String(filters.limit ?? 50),
    offset: String(filters.offset ?? 0),
    sort_by: filters.sort_by || "tag",
    sort_order: filters.sort_order || "asc",
  });

  const appendIfNotEmpty = (key: string, value?: string) => {
    if (!value) {
      return;
    }
    const trimmed = value.trim();
    if (!trimmed) {
      return;
    }
    query.set(key, trimmed);
  };

  appendIfNotEmpty("platform_id", filters.platform_id);
  appendIfNotEmpty("subscription_id", filters.subscription_id);
  appendIfNotEmpty("tag_keyword", filters.tag_keyword);
  appendIfNotEmpty("continent", filters.continent?.toLowerCase());
  appendIfNotEmpty("region", filters.region?.toLowerCase());
  appendIfNotEmpty("egress_ip", filters.egress_ip);
  appendIfNotEmpty("probed_since", filters.probed_since);

  if (filters.circuit_open !== undefined) {
    query.set("circuit_open", String(filters.circuit_open));
  }
  if (filters.has_outbound !== undefined) {
    query.set("has_outbound", String(filters.has_outbound));
  }
  if (filters.enabled !== undefined) {
    query.set("enabled", String(filters.enabled));
  }

  if (filters.min_fraud_score !== undefined) {
    query.set("min_fraud_score", String(filters.min_fraud_score));
  }
  if (filters.max_fraud_score !== undefined) {
    query.set("max_fraud_score", String(filters.max_fraud_score));
  }
  if (filters.ip_type && filters.ip_type !== "any") {
    query.set("ip_type", filters.ip_type);
  }
  if (filters.native && filters.native !== "any") {
    query.set("native", filters.native);
  }
  appendIfNotEmpty("asn", filters.asn);
  if (filters.has_ipinfo !== undefined) {
    query.set("has_ipinfo", String(filters.has_ipinfo));
  }
  if (filters.min_latency_ms !== undefined) {
    query.set("min_latency_ms", String(filters.min_latency_ms));
  }
  if (filters.max_latency_ms !== undefined) {
    query.set("max_latency_ms", String(filters.max_latency_ms));
  }
  if (filters.has_latency !== undefined) {
    query.set("has_latency", String(filters.has_latency));
  }

  const data = await apiRequest<PageResponse<ApiNodeSummary>>(`${basePath}?${query.toString()}`);
  return {
    ...data,
    items: data.items.map(normalizeNode),
  };
}

export async function getNode(hash: string): Promise<NodeSummary> {
  const data = await apiRequest<ApiNodeSummary>(`${basePath}/${hash}`);
  return normalizeNode(data);
}

export async function probeEgress(hash: string): Promise<EgressProbeResult> {
  return apiRequest<EgressProbeResult>(`${basePath}/${hash}/actions/probe-egress`, {
    method: "POST",
  });
}

export async function probeLatency(hash: string): Promise<LatencyProbeResult> {
  return apiRequest<LatencyProbeResult>(`${basePath}/${hash}/actions/probe-latency`, {
    method: "POST",
  });
}

export async function probeIPInfo(hash: string): Promise<NodeIPInfo> {
  return apiRequest<NodeIPInfo>(`${basePath}/${hash}/actions/probe-ipinfo`, {
    method: "POST",
  });
}

export async function exportNode(hash: string): Promise<NodeExport> {
  return apiRequest<NodeExport>(`${basePath}/${hash}/export`);
}
