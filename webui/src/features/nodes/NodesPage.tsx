import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createColumnHelper } from "@tanstack/react-table";
import { AlertTriangle, Copy, Eraser, ExternalLink, Globe, RefreshCw, Shield, Sparkles, X, Zap } from "lucide-react";
import { useEffect, useMemo, useRef, useState, type CSSProperties, type MouseEvent as ReactMouseEvent } from "react";
import { useLocation } from "react-router-dom";
import { Badge } from "../../components/ui/Badge";
import { Button } from "../../components/ui/Button";
import { DataTable } from "../../components/ui/DataTable";
import { Card } from "../../components/ui/Card";
import { Input } from "../../components/ui/Input";
import { OffsetPagination } from "../../components/ui/OffsetPagination";
import { Select } from "../../components/ui/Select";
import { ToastContainer } from "../../components/ui/Toast";
import { useToast } from "../../hooks/useToast";
import { useI18n } from "../../i18n";
import { copyTextToClipboard } from "../../lib/clipboard";
import { formatApiErrorMessage } from "../../lib/error-message";
import { readPageSize, savePageSize } from "../../lib/page-size";
import { formatDateTime, formatRelativeTime } from "../../lib/time";
import { listPlatforms } from "../platforms/api";
import type { Platform } from "../platforms/types";
import { listSubscriptions } from "../subscriptions/api";
import { exportNode, getNode, listNodes, probeEgress, probeIPInfo, probeLatency } from "./api";
import {
  exportFormatLabel,
  getExportContent,
  NODE_EXPORT_FORMATS,
  readPreferredExportFormat,
  savePreferredExportFormat,
} from "./export-utils";
import { NodeExportPanel } from "./NodeExportPanel";
import type { NodeExport, NodeExportFormat, NodeIPInfo, NodeSummary } from "./types";
import { getAllContinents, getAllRegions, getRegionName } from "./regions";
import type {
  NodeIPInfoPresenceFilter,
  NodeIPTypeFilter,
  NodeListFilters,
  NodeNativeFilter,
  NodeSortBy,
  SortOrder,
} from "./types";

type NodeStatusFilter = "all" | "healthy" | "circuit_open" | "error" | "disabled";
type NodeDisplayStatus = "healthy" | "circuit_open" | "pending_test" | "error" | "disabled";
type ProbeAction = "egress" | "latency" | "ipinfo";
type CopyMenuState = {
  node: NodeSummary;
  top: number;
  left: number;
  data?: NodeExport;
  loading: boolean;
  error?: string;
};

type NodeFilterDraft = {
  platform_id: string;
  subscription_id: string;
  tag_keyword: string;
  continent: string;
  region: string;
  egress_ip: string;
  status: NodeStatusFilter;
  ip_type: NodeIPTypeFilter;
  native: NodeNativeFilter;
  ipinfo_presence: NodeIPInfoPresenceFilter;
  min_fraud_score: string;
  max_fraud_score: string;
  asn: string;
  min_latency_ms: string;
  max_latency_ms: string;
  has_latency: boolean | undefined;
};

const defaultFilterDraft: NodeFilterDraft = {
  platform_id: "",
  subscription_id: "",
  tag_keyword: "",
  continent: "",
  region: "",
  egress_ip: "",
  status: "all",
  ip_type: "any",
  native: "any",
  ipinfo_presence: "all",
  min_fraud_score: "",
  max_fraud_score: "",
  asn: "",
  min_latency_ms: "",
  max_latency_ms: "",
  has_latency: undefined,
};

function parseIPTypeParam(value: string | null): NodeIPTypeFilter {
  return value === "residential" || value === "hosting" ? value : "any";
}

function parseNativeParam(value: string | null): NodeNativeFilter {
  return value === "native" || value === "broadcast" ? value : "any";
}

// parseScoreInput keeps only a valid 0-100 integer string; anything else is
// dropped so the UI never sends an invalid filter.
function parseScoreInput(raw: string): number | undefined {
  const trimmed = raw.trim();
  if (!trimmed) {
    return undefined;
  }
  const value = Number(trimmed);
  if (!Number.isInteger(value) || value < 0 || value > 100) {
    return undefined;
  }
  return value;
}

// parseLatencyInput keeps only a valid non-negative integer in milliseconds.
function parseLatencyInput(raw: string): number | undefined {
  const trimmed = raw.trim();
  if (!trimmed) {
    return undefined;
  }
  const value = Number(trimmed);
  if (!Number.isInteger(value) || value < 0) {
    return undefined;
  }
  return value;
}

const PAGE_SIZE_OPTIONS = [20, 50, 100, 200, 500, 1000, 2000, 5000] as const;
const EMPTY_PLATFORMS: Platform[] = [];
const NODE_FILTER_ITEM_STYLE: CSSProperties = {
  flex: "1 1 120px",
  minWidth: "80px",
  display: "flex",
  flexDirection: "column",
  gap: "0.25rem",
};
const NODE_FILTER_CONTROL_STYLE: CSSProperties = {
  width: "100%",
  padding: "4px 8px",
  fontSize: "0.875rem",
  minHeight: "32px",
  height: "32px",
};

function parseBoolParam(value: string | null): boolean | undefined {
  if (value === null) {
    return undefined;
  }

  const normalized = value.trim().toLowerCase();
  if (normalized === "true" || normalized === "1") {
    return true;
  }
  if (normalized === "false" || normalized === "0") {
    return false;
  }

  return undefined;
}

function parseStatusParam(value: string | null): NodeStatusFilter | undefined {
  if (value === null) {
    return undefined;
  }

  const normalized = value.trim().toLowerCase();
  if (normalized === "all" || normalized === "healthy" || normalized === "circuit_open" || normalized === "error" || normalized === "disabled") {
    return normalized;
  }

  return undefined;
}

function statusFromQuery(params: URLSearchParams): NodeStatusFilter {
  const explicitStatus = parseStatusParam(params.get("status"));
  if (explicitStatus) {
    return explicitStatus;
  }

  const hasOutbound = parseBoolParam(params.get("has_outbound"));
  const circuitOpen = parseBoolParam(params.get("circuit_open"));
  const enabled = parseBoolParam(params.get("enabled"));

  if (enabled === false) {
    return "disabled";
  }

  if (hasOutbound === false) {
    return "error";
  }
  if (hasOutbound === true && circuitOpen === true) {
    return "circuit_open";
  }
  if (hasOutbound === true && circuitOpen === false) {
    return "healthy";
  }

  return "all";
}

function trimQueryValue(params: URLSearchParams, key: string): string {
  return params.get(key)?.trim() ?? "";
}

function draftFromQuery(search: string): NodeFilterDraft {
  const params = new URLSearchParams(search);
  const tagKeyword = trimQueryValue(params, "tag_keyword") || trimQueryValue(params, "tag");

  return {
    platform_id: trimQueryValue(params, "platform_id"),
    subscription_id: trimQueryValue(params, "subscription_id"),
    tag_keyword: tagKeyword,
    continent: trimQueryValue(params, "continent").toLowerCase(),
    region: trimQueryValue(params, "region").toUpperCase(),
    egress_ip: trimQueryValue(params, "egress_ip"),
    status: statusFromQuery(params),
    ip_type: parseIPTypeParam(params.get("ip_type")),
    native: parseNativeParam(params.get("native")),
    ipinfo_presence:
      parseBoolParam(params.get("has_ipinfo")) === true
        ? "with"
        : parseBoolParam(params.get("has_ipinfo")) === false
          ? "without"
          : "all",
    min_fraud_score: trimQueryValue(params, "min_fraud_score"),
    max_fraud_score: trimQueryValue(params, "max_fraud_score"),
    asn: trimQueryValue(params, "asn"),
    min_latency_ms: trimQueryValue(params, "min_latency_ms"),
    max_latency_ms: trimQueryValue(params, "max_latency_ms"),
    has_latency: parseBoolParam(params.get("has_latency")),
  };
}



function draftToActiveFilters(draft: NodeFilterDraft): NodeListFilters {
  let circuit_open: boolean | undefined = undefined;
  let has_outbound: boolean | undefined = undefined;
  let enabled: boolean | undefined = undefined;

  switch (draft.status) {
    case "healthy":
      enabled = true;
      has_outbound = true;
      circuit_open = false;
      break;
    case "circuit_open":
      enabled = true;
      has_outbound = true;
      circuit_open = true;
      break;
    case "error":
      enabled = true;
      has_outbound = false;
      break;
    case "disabled":
      enabled = false;
      break;
    case "all":
    default:
      break;
  }

  let has_ipinfo: boolean | undefined = undefined;
  if (draft.ipinfo_presence === "with") {
    has_ipinfo = true;
  } else if (draft.ipinfo_presence === "without") {
    has_ipinfo = false;
  }

  const minLatency = parseLatencyInput(draft.min_latency_ms);
  const maxLatency = parseLatencyInput(draft.max_latency_ms);
  // Avoid firing an invalid min > max query while the user is typing both bounds.
  const validLatencyRange =
    minLatency === undefined || maxLatency === undefined || minLatency <= maxLatency;
  const minFraud = parseScoreInput(draft.min_fraud_score);
  const maxFraud = parseScoreInput(draft.max_fraud_score);
  const validFraudRange =
    minFraud === undefined || maxFraud === undefined || minFraud <= maxFraud;

  return {
    platform_id: draft.platform_id,
    subscription_id: draft.subscription_id,
    tag_keyword: draft.tag_keyword,
    continent: draft.continent || undefined,
    region: draft.region,
    egress_ip: draft.egress_ip,
    enabled,
    circuit_open,
    has_outbound,
    ip_type: draft.ip_type === "any" ? undefined : draft.ip_type,
    native: draft.native === "any" ? undefined : draft.native,
    min_fraud_score: validFraudRange ? minFraud : undefined,
    max_fraud_score: validFraudRange ? maxFraud : undefined,
    asn: draft.asn.trim() || undefined,
    has_ipinfo,
    min_latency_ms: validLatencyRange ? minLatency : undefined,
    max_latency_ms: validLatencyRange ? maxLatency : undefined,
    has_latency: draft.has_latency,
  };
}

function firstTag(node: { display_tag?: string; tags: { tag: string }[] }): string {
  if (node.display_tag && node.display_tag.trim()) {
    return node.display_tag;
  }
  if (!node.tags.length) {
    return "-";
  }
  return node.tags[0].tag;
}

function hasReferenceLatency(node: NodeSummary): node is NodeSummary & { reference_latency_ms: number } {
  return typeof node.reference_latency_ms === "number";
}

function isPendingTestNode(node: NodeSummary): boolean {
  return Boolean(node.circuit_open_since) && node.failure_count === 0;
}

function getNodeDisplayStatus(node: NodeSummary): NodeDisplayStatus {
  if (!node.enabled) {
    return "disabled";
  }
  if (!node.has_outbound) {
    return "error";
  }
  if (isPendingTestNode(node)) {
    return "pending_test";
  }
  if (node.circuit_open_since) {
    return "circuit_open";
  }
  return "healthy";
}

function referenceLatencyColor(latencyMs: number): string {
  if (!Number.isFinite(latencyMs)) {
    return "var(--text-secondary)";
  }
  if (latencyMs <= 400) {
    return "var(--success)";
  }
  if (latencyMs <= 1000) {
    return "var(--warning)";
  }
  return "var(--danger)";
}

function displayableReferenceLatencyMs(node: NodeSummary): number | null {
  if (getNodeDisplayStatus(node) !== "healthy") {
    return null;
  }
  if (!hasReferenceLatency(node)) {
    return null;
  }
  return node.reference_latency_ms;
}


type RiskBadgeVariant = "success" | "warning" | "danger" | "neutral";

function riskLevelBadgeVariant(level: NodeIPInfo["risk_level"] | undefined): RiskBadgeVariant {
  switch (level) {
    case "very_clean":
    case "clean":
      return "success";
    case "neutral":
      return "neutral";
    case "light_risk":
    case "medium_risk":
      return "warning";
    case "high_risk":
      return "danger";
    default:
      return "neutral";
  }
}

function riskScoreColor(score: number): string {
  if (!Number.isFinite(score)) {
    return "var(--text-secondary)";
  }
  if (score < 25) {
    return "var(--success)";
  }
  if (score < 50) {
    return "var(--warning)";
  }
  return "var(--danger)";
}

// IPPure reports isBroadcast=true for non-native (broadcast) addresses and
// isResidential=true for ISP/residential pools. Everything else is a data
// center address.
function ipPurityLabels(info: NodeIPInfo, t: (key: string) => string): { native: string; usage: string } {
  return {
    native: info.is_broadcast ? t("广播 IP") : t("原生 IP"),
    usage: info.is_residential ? t("住宅 IP") : t("机房 IP"),
  };
}

function formatLatency(value: number): string {
  if (!Number.isFinite(value)) {
    return "-";
  }
  return `${value.toFixed(0)} ms`;
}

function sortIndicator(active: boolean, order: SortOrder): string {
  if (!active) {
    return "↕";
  }
  return order === "asc" ? "▲" : "▼";
}

function regionToFlag(region: string | undefined): string {
  if (!region || region.length !== 2) {
    return region || "-";
  }
  const code = region.toUpperCase();
  const flag = String.fromCodePoint(...[...code].map((c) => c.charCodeAt(0) + 127397));
  const name = getRegionName(code);
  return name ? `${flag} ${code} (${name})` : `${flag} ${code}`;
}

export function NodesPage() {
  const { locale, t } = useI18n();
  const location = useLocation();
  const [draftFilters, setDraftFilters] = useState<NodeFilterDraft>(() => draftFromQuery(location.search));
  const [activeFilters, setActiveFilters] = useState<NodeListFilters>(() =>
    draftToActiveFilters(draftFromQuery(location.search))
  );
  const [sortBy, setSortBy] = useState<NodeSortBy>("tag");
  const [sortOrder, setSortOrder] = useState<SortOrder>("asc");
  const [page, setPage] = useState(0);
  const [pageSize, setPageSize] = useState<number>(() => readPageSize("nodes", PAGE_SIZE_OPTIONS, 200));
  const [selectedNodeHash, setSelectedNodeHash] = useState("");
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [preferredExportFormat, setPreferredExportFormat] = useState<NodeExportFormat>(() =>
    readPreferredExportFormat()
  );
  const [copyMenu, setCopyMenu] = useState<CopyMenuState | null>(null);
  const [pendingEgressHashes, setPendingEgressHashes] = useState<Set<string>>(() => new Set());
  const [pendingLatencyHashes, setPendingLatencyHashes] = useState<Set<string>>(() => new Set());
  const [pendingIPInfoHashes, setPendingIPInfoHashes] = useState<Set<string>>(() => new Set());
  const { toasts, showToast, dismissToast } = useToast();
  const pendingEgressHashesRef = useRef<Set<string>>(new Set());
  const pendingLatencyHashesRef = useRef<Set<string>>(new Set());
  const pendingIPInfoHashesRef = useRef<Set<string>>(new Set());
  const copyMenuRef = useRef<HTMLDivElement | null>(null);
  const copyMenuRequestIdRef = useRef(0);

  const queryClient = useQueryClient();

  const allContinents = useMemo(() => getAllContinents(), [locale]);
  const allRegions = useMemo(() => getAllRegions(), [locale]);

  const platformsQuery = useQuery({
    queryKey: ["platforms", "all"],
    queryFn: async () => {
      const data = await listPlatforms({
        limit: 100000,
        offset: 0,
      });
      return data.items;
    },
    staleTime: 60_000,
  });
  const platforms = platformsQuery.data ?? EMPTY_PLATFORMS;

  const subscriptionsQuery = useQuery({
    queryKey: ["subscriptions", "all"],
    queryFn: async () => {
      const data = await listSubscriptions({
        limit: 100000,
        offset: 0,
      });
      return data.items;
    },
    staleTime: 60_000,
  });
  const subscriptions = subscriptionsQuery.data ?? [];

  const nodesQuery = useQuery({
    queryKey: ["nodes", activeFilters, sortBy, sortOrder, page, pageSize],
    queryFn: () =>
      listNodes({
        ...activeFilters,
        sort_by: sortBy,
        sort_order: sortOrder,
        limit: pageSize,
        offset: page * pageSize,
      }),
    refetchInterval: 30_000,
    placeholderData: (prev) => prev,
  });

  const nodesPage = nodesQuery.data ?? {
    items: [],
    total: 0,
    limit: pageSize,
    offset: page * pageSize,
    unique_egress_ips: 0,
    unique_healthy_egress_ips: 0,
  };
  const nodes = nodesPage.items;

  const totalPages = Math.max(1, Math.ceil(nodesPage.total / pageSize));

  const selectedNode = useMemo(() => {
    if (!selectedNodeHash) {
      return null;
    }
    return nodes.find((item) => item.node_hash === selectedNodeHash) ?? null;
  }, [nodes, selectedNodeHash]);

  const selectedHash = selectedNodeHash;

  const nodeDetailQuery = useQuery({
    queryKey: ["node", selectedHash],
    queryFn: () => getNode(selectedHash),
    enabled: Boolean(selectedHash) && drawerOpen,
    refetchInterval: 30_000,
  });

  const detailNode = nodeDetailQuery.data ?? selectedNode;
  const drawerVisible = drawerOpen && Boolean(selectedHash);

  const nodeExportQuery = useQuery({
    queryKey: ["node-export", selectedHash],
    queryFn: () => exportNode(selectedHash),
    enabled: drawerVisible && Boolean(detailNode) && !detailNode?.parent_hash,
    staleTime: 60_000,
  });

  const handleSelectExportFormat = (format: NodeExportFormat) => {
    savePreferredExportFormat(format);
    setPreferredExportFormat(format);
  };

  useEffect(() => {
    if (!copyMenu) {
      return;
    }

    const onMouseDown = (event: MouseEvent) => {
      if (copyMenuRef.current && copyMenuRef.current.contains(event.target as Node)) {
        return;
      }
      setCopyMenu(null);
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        setCopyMenu(null);
      }
    };
    const closeMenu = () => setCopyMenu(null);

    window.addEventListener("mousedown", onMouseDown);
    window.addEventListener("keydown", onKeyDown);
    window.addEventListener("resize", closeMenu);
    window.addEventListener("scroll", closeMenu, true);
    return () => {
      window.removeEventListener("mousedown", onMouseDown);
      window.removeEventListener("keydown", onKeyDown);
      window.removeEventListener("resize", closeMenu);
      window.removeEventListener("scroll", closeMenu, true);
    };
  }, [copyMenu]);

  useEffect(() => {
    if (!drawerVisible) {
      return;
    }

    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape") {
        return;
      }
      setDrawerOpen(false);
    };

    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [drawerVisible]);

  const openDrawer = (hash: string) => {
    setCopyMenu(null);
    setSelectedNodeHash(hash);
    setDrawerOpen(true);
  };

  const openCopyMenu = async (event: ReactMouseEvent<HTMLButtonElement>, node: NodeSummary) => {
    event.stopPropagation();
    if (copyMenu?.node.node_hash === node.node_hash) {
      setCopyMenu(null);
      return;
    }

    const rect = event.currentTarget.getBoundingClientRect();
    const menuWidth = 228;
    const estimatedHeight = node.parent_hash ? 120 : 230;
    const viewportWidth = window.innerWidth;
    const viewportHeight = window.innerHeight;
    const left = Math.max(8, Math.min(rect.right - menuWidth, viewportWidth - menuWidth - 8));
    const top =
      rect.bottom + 6 + estimatedHeight > viewportHeight && rect.top - 6 - estimatedHeight >= 8
        ? rect.top - estimatedHeight - 6
        : Math.min(rect.bottom + 6, viewportHeight - estimatedHeight - 8);

    if (node.parent_hash) {
      setCopyMenu({ node, top: Math.max(8, top), left, loading: false });
      return;
    }

    const cached = queryClient.getQueryData<NodeExport>(["node-export", node.node_hash]);
    if (cached) {
      setCopyMenu({ node, top: Math.max(8, top), left, data: cached, loading: false });
      return;
    }

    const requestId = ++copyMenuRequestIdRef.current;
    setCopyMenu({ node, top: Math.max(8, top), left, loading: true });

    try {
      const data = await queryClient.fetchQuery({
        queryKey: ["node-export", node.node_hash],
        queryFn: () => exportNode(node.node_hash),
        staleTime: 60_000,
      });
      if (copyMenuRequestIdRef.current !== requestId) {
        return;
      }
      setCopyMenu((prev) =>
        prev && prev.node.node_hash === node.node_hash ? { ...prev, data, loading: false } : prev
      );
    } catch (error) {
      if (copyMenuRequestIdRef.current !== requestId) {
        return;
      }
      const message = formatApiErrorMessage(error, t);
      setCopyMenu((prev) =>
        prev && prev.node.node_hash === node.node_hash ? { ...prev, loading: false, error: message } : prev
      );
    }
  };

  const handleQuickCopyFormat = async (node: NodeSummary, data: NodeExport, format: NodeExportFormat) => {
    const content = getExportContent(data, format);
    if (!content) {
      return;
    }
    try {
      await copyTextToClipboard(content);
      setCopyMenu(null);
      showToast(
        "success",
        t("已复制 {{format}}：{{name}}", {
          format: exportFormatLabel(format),
          name: firstTag(node),
        })
      );
    } catch {
      showToast("error", t("复制失败，请手动选中内容复制"));
    }
  };

  const refreshNodes = async () => {
    await queryClient.invalidateQueries({ queryKey: ["nodes"] });
    if (selectedHash) {
      await queryClient.invalidateQueries({ queryKey: ["node", selectedHash] });
    }
  };

  const probeEgressMutation = useMutation({
    mutationFn: async (hash: string) => probeEgress(hash),
    onSuccess: async (result) => {
      await refreshNodes();
      showToast(
        "success",
        t("出口探测完成：出口 IP={{ip}}，区域={{region}}，延迟={{latency}}", {
          ip: result.egress_ip || "-",
          region: result.region || "-",
          latency: formatLatency(result.latency_ewma_ms),
        })
      );
    },
    onError: async (error) => {
      await refreshNodes();
      showToast("error", formatApiErrorMessage(error, t));
    },
  });

  const probeLatencyMutation = useMutation({
    mutationFn: async (hash: string) => probeLatency(hash),
    onSuccess: async (result) => {
      await refreshNodes();
      showToast("success", t("延迟探测完成：延迟={{latency}}", { latency: formatLatency(result.latency_ewma_ms) }));
    },
    onError: async (error) => {
      await refreshNodes();
      showToast("error", formatApiErrorMessage(error, t));
    },
  });

  const probeIPInfoMutation = useMutation({
    mutationFn: async (hash: string) => probeIPInfo(hash),
    onSuccess: async (result) => {
      await refreshNodes();
      showToast(
        "success",
        t("IP 画像探测完成：{{ip}} · AS{{asn}} · 风险 {{score}}", {
          ip: result.ip || "-",
          asn: String(result.asn || "-"),
          score: String(result.fraud_score ?? "-"),
        })
      );
    },
    onError: async (error) => {
      await refreshNodes();
      showToast("error", formatApiErrorMessage(error, t));
    },
  });

  const markProbePending = (hash: string, action: ProbeAction): boolean => {
    const ref = action === "egress"
      ? pendingEgressHashesRef
      : action === "latency"
        ? pendingLatencyHashesRef
        : pendingIPInfoHashesRef;
    const set = action === "egress"
      ? setPendingEgressHashes
      : action === "latency"
        ? setPendingLatencyHashes
        : setPendingIPInfoHashes;
    if (ref.current.has(hash)) {
      return false;
    }

    const next = new Set(ref.current);
    next.add(hash);
    ref.current = next;
    set(next);
    return true;
  };

  const clearProbePending = (hash: string, action: ProbeAction) => {
    const ref = action === "egress"
      ? pendingEgressHashesRef
      : action === "latency"
        ? pendingLatencyHashesRef
        : pendingIPInfoHashesRef;
    const set = action === "egress"
      ? setPendingEgressHashes
      : action === "latency"
        ? setPendingLatencyHashes
        : setPendingIPInfoHashes;
    if (!ref.current.has(hash)) {
      return;
    }
    const next = new Set(ref.current);
    next.delete(hash);
    ref.current = next;
    set(next);
  };

  const isProbePending = (hash: string, action: ProbeAction): boolean => {
    if (action === "egress") return pendingEgressHashes.has(hash);
    if (action === "latency") return pendingLatencyHashes.has(hash);
    return pendingIPInfoHashes.has(hash);
  };

  const runProbeEgress = async (hash: string) => {
    if (!markProbePending(hash, "egress")) {
      return;
    }
    try {
      await probeEgressMutation.mutateAsync(hash);
    } catch {
      // Mutation callbacks already surface the failure to the user.
    } finally {
      clearProbePending(hash, "egress");
    }
  };

  const runProbeIPInfo = async (hash: string) => {
    if (!markProbePending(hash, "ipinfo")) {
      return;
    }
    try {
      await probeIPInfoMutation.mutateAsync(hash);
    } catch {
      // Mutation callbacks already surface the failure to the user.
    } finally {
      clearProbePending(hash, "ipinfo");
    }
  };

  const runProbeLatency = async (hash: string) => {
    if (!markProbePending(hash, "latency")) {
      return;
    }
    try {
      await probeLatencyMutation.mutateAsync(hash);
    } catch {
      // Mutation callbacks already surface the failure to the user.
    } finally {
      clearProbePending(hash, "latency");
    }
  };

  const handleFilterChange = (key: keyof NodeFilterDraft, value: string) => {
    setDraftFilters((prev) => {
      const next = { ...prev, [key]: value };
      setActiveFilters(draftToActiveFilters(next));
      setSelectedNodeHash("");
      setDrawerOpen(false);
      setPage(0);
      return next;
    });
  };

  const resetFilters = () => {
    setDraftFilters(defaultFilterDraft);
    setActiveFilters(draftToActiveFilters(defaultFilterDraft));
    setSelectedNodeHash("");
    setDrawerOpen(false);
    setPage(0);
  };

  const changeSort = (target: NodeSortBy) => {
    if (sortBy === target) {
      setSortOrder((prev) => (prev === "asc" ? "desc" : "asc"));
    } else {
      setSortBy(target);
      setSortOrder("asc");
    }
    setPage(0);
  };

  const changePageSize = (next: number) => {
    savePageSize("nodes", next);
    setPageSize(next);
    setPage(0);
  };

  const col = createColumnHelper<NodeSummary>();

  const nodeColumns = [
    col.accessor((row) => firstTag(row), {
      id: "tag",
      header: () => (
        <button type="button" className="table-sort-btn" onClick={() => changeSort("tag")}>
          {t("节点名")}
          <span>{sortIndicator(sortBy === "tag", sortOrder)}</span>
        </button>
      ),
      cell: (info) => (
        <div className="nodes-tag-cell">
          <span title={info.getValue() as string}>{info.getValue() as string}</span>
          {info.row.original.warp_family ? <Badge variant="neutral">WARP-{info.row.original.warp_family}</Badge> : null}
        </div>
      ),
    }),
    col.accessor("region", {
      header: () => (
        <button type="button" className="table-sort-btn" onClick={() => changeSort("region")}>
          {t("区域")}
          <span>{sortIndicator(sortBy === "region", sortOrder)}</span>
        </button>
      ),
      cell: (info) => {
        const val = regionToFlag(info.getValue());
        return (
          <div style={{ maxWidth: "100px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }} title={val}>
            {val}
          </div>
        );
      },
    }),
    col.accessor("egress_ip", {
      header: t("出口 IP"),
      cell: (info) => {
        const val = info.getValue() || "-";
        return (
          <div style={{ maxWidth: "100px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }} title={val}>
            {val}
          </div>
        );
      },
    }),
    col.display({
      id: "ipinfo",
      header: () => (
        <button type="button" className="table-sort-btn" onClick={() => changeSort("fraud_score")}>
          {t("IP 属性")}
          <span>{sortIndicator(sortBy === "fraud_score", sortOrder)}</span>
        </button>
      ),
      cell: (info) => {
        const node = info.row.original;
        if (!node.ipinfo) {
          return <span className="muted">-</span>;
        }
        const labels = ipPurityLabels(node.ipinfo, t);
        return (
          <div style={{ display: "flex", flexDirection: "column", gap: "2px", maxWidth: "150px" }}>
            <div style={{ display: "flex", gap: "4px", flexWrap: "wrap" }}>
              <Badge variant={node.ipinfo.is_broadcast ? "warning" : "success"}>{labels.native}</Badge>
              <Badge variant={node.ipinfo.is_residential ? "success" : "neutral"}>{labels.usage}</Badge>
            </div>
            <small
              title={`AS${node.ipinfo.asn} ${node.ipinfo.as_organization}`}
              style={{
                color: riskScoreColor(node.ipinfo.fraud_score),
                overflow: "hidden",
                textOverflow: "ellipsis",
                whiteSpace: "nowrap",
              }}
            >
              {t("风险 {{score}}", { score: node.ipinfo.fraud_score })} · AS{node.ipinfo.asn}
            </small>
          </div>
        );
      },
    }),
    col.display({
      id: "reference_latency_ms",
      header: () => (
        <button type="button" className="table-sort-btn" onClick={() => changeSort("latency")}>
          {t("参考延迟")}
          <span>{sortIndicator(sortBy === "latency", sortOrder)}</span>
        </button>
      ),
      cell: (info) => {
        const node = info.row.original;
        const latencyMs = displayableReferenceLatencyMs(node);
        if (latencyMs === null) {
          return "-";
        }
        return (
          <span style={{ color: referenceLatencyColor(latencyMs), fontWeight: 600 }}>
            {formatLatency(latencyMs)}
          </span>
        );
      },
    }),
    col.accessor("last_latency_probe_attempt", {
      header: t("上次探测"),
      cell: (info) => formatRelativeTime(info.getValue()),
    }),
    col.accessor("failure_count", {
      header: () => (
        <button type="button" className="table-sort-btn" onClick={() => changeSort("failure_count")}>
          {t("连续失败")}
          <span>{sortIndicator(sortBy === "failure_count", sortOrder)}</span>
        </button>
      ),
      cell: (info) => {
        const node = info.row.original;
        return !node.has_outbound ? "-" : node.failure_count;
      },
    }),
    col.display({
      id: "status",
      header: t("状态"),
      cell: (info) => {
        const node = info.row.original;
        const status = getNodeDisplayStatus(node);
        if (status === "disabled") return <Badge variant="neutral">{t("禁用")}</Badge>;
        if (status === "error") return <Badge variant="danger">{t("错误")}</Badge>;
        if (status === "pending_test") return <Badge variant="muted">{t("待测")}</Badge>;
        if (status === "circuit_open") return <Badge variant="warning">{t("熔断")}</Badge>;
        return <Badge variant="success">{t("健康")}</Badge>;
      },
    }),
    col.accessor("created_at", {
      header: () => (
        <button type="button" className="table-sort-btn" onClick={() => changeSort("created_at")}>
          {t("创建时间")}
          <span>{sortIndicator(sortBy === "created_at", sortOrder)}</span>
        </button>
      ),
      cell: (info) => {
        const val = formatDateTime(info.getValue());
        if (val === "-") return val;
        const parts = val.split(" ");
        if (parts.length >= 2) {
          return (
            <div className="logs-cell-stack">
              <span>{parts[0]}</span>
              <small>{parts.slice(1).join(" ")}</small>
            </div>
          );
        }
        return val;
      },
    }),
    col.display({
      id: "actions",
      header: t("操作"),
      cell: (info) => {
        const node = info.row.original;
        return (
          <div className="subscriptions-row-actions" onClick={(event) => event.stopPropagation()}>
            <Button
              size="sm"
              variant="ghost"
              title={t("复制节点配置")}
              aria-label={t("复制节点配置")}
              onClick={(event) => void openCopyMenu(event, node)}
            >
              <Copy size={14} />
            </Button>
            <Button
              size="sm"
              variant="ghost"
              title={t("触发出口探测")}
              onClick={() => void runProbeEgress(node.node_hash)}
              disabled={isProbePending(node.node_hash, "egress")}
            >
              <Globe size={14} />
            </Button>
            <Button
              size="sm"
              variant="ghost"
              title={t("触发延迟探测")}
              onClick={() => void runProbeLatency(node.node_hash)}
              disabled={isProbePending(node.node_hash, "latency")}
            >
              <Zap size={14} />
            </Button>
            <Button
              size="sm"
              variant="ghost"
              title={t("触发 IP 画像探测")}
              onClick={() => void runProbeIPInfo(node.node_hash)}
              disabled={isProbePending(node.node_hash, "ipinfo")}
            >
              <Shield size={14} />
            </Button>
          </div>
        );
      },
    }),
  ];

  return (
    <section className="nodes-page">
      <header className="module-header">
        <div>
          <h2>{t("节点池")}</h2>
          <p className="module-description">{t("快速定位异常节点并进行探测处理。")}</p>
        </div>
      </header>

      <ToastContainer toasts={toasts} onDismiss={dismissToast} />

      <Card className="filter-card platform-list-card platform-directory-card">
        <div className="list-card-header">
          <div>
            <h3>{t("节点列表")}</h3>
            <p>{t("共 {{total}} 个节点，{{healthy}} 个健康 IP", { total: nodesPage.total, healthy: nodesPage.unique_healthy_egress_ips })}</p>
          </div>

          <div
            className="nodes-inline-filters"
            style={{
              display: "flex",
              flexWrap: "wrap",
              gap: "0.5rem",
              alignItems: "flex-end",
            }}
          >
            <div style={NODE_FILTER_ITEM_STYLE}>
              <label htmlFor="node-tag-keyword" style={{ fontSize: "0.75rem", color: "var(--text-secondary)" }}>
                {t("节点名")}
              </label>
              <Input
                id="node-tag-keyword"
                value={draftFilters.tag_keyword}
                onChange={(event) => handleFilterChange("tag_keyword", event.target.value)}
                placeholder={t("模糊搜索")}
                style={NODE_FILTER_CONTROL_STYLE}
              />
            </div>

            <div style={NODE_FILTER_ITEM_STYLE}>
              <label htmlFor="node-platform-id" style={{ fontSize: "0.75rem", color: "var(--text-secondary)" }}>
                {t("被此平台路由")}
              </label>
              <Select
                id="node-platform-id"
                value={draftFilters.platform_id}
                onChange={(event) => handleFilterChange("platform_id", event.target.value)}
                style={NODE_FILTER_CONTROL_STYLE}
              >
                <option value="">{t("无限制")}</option>
                {platforms.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </Select>
            </div>

            <div style={NODE_FILTER_ITEM_STYLE}>
              <label htmlFor="node-subscription-id" style={{ fontSize: "0.75rem", color: "var(--text-secondary)" }}>
                {t("来自此订阅")}
              </label>
              <Select
                id="node-subscription-id"
                value={draftFilters.subscription_id}
                onChange={(event) => handleFilterChange("subscription_id", event.target.value)}
                style={NODE_FILTER_CONTROL_STYLE}
              >
                <option value="">{t("全部")}</option>
                {subscriptions.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </Select>
            </div>

            <div style={NODE_FILTER_ITEM_STYLE}>
              <label htmlFor="node-continent" style={{ fontSize: "0.75rem", color: "var(--text-secondary)" }}>
                {t("大区")}
              </label>
              <Select
                id="node-continent"
                value={draftFilters.continent}
                onChange={(event) => handleFilterChange("continent", event.target.value)}
                style={NODE_FILTER_CONTROL_STYLE}
              >
                <option value="">{t("全部")}</option>
                {allContinents.map((c) => (
                  <option key={c.code} value={c.code}>
                    {c.label} ({c.code.toUpperCase()})
                  </option>
                ))}
              </Select>
            </div>

            <div style={NODE_FILTER_ITEM_STYLE}>
              <label htmlFor="node-region" style={{ fontSize: "0.75rem", color: "var(--text-secondary)" }}>
                {t("区域")}
              </label>
              <Select
                id="node-region"
                value={draftFilters.region}
                onChange={(event) => handleFilterChange("region", event.target.value)}
                style={NODE_FILTER_CONTROL_STYLE}
              >
                <option value="">{t("全部")}</option>
                {allRegions.map((r) => (
                  <option key={r.code} value={r.code}>
                    {r.name}
                  </option>
                ))}
              </Select>
            </div>

            <div style={NODE_FILTER_ITEM_STYLE}>
              <label htmlFor="node-egress-ip" style={{ fontSize: "0.75rem", color: "var(--text-secondary)" }}>
                {t("出口 IP")}
              </label>
              <Input
                id="node-egress-ip"
                value={draftFilters.egress_ip}
                onChange={(event) => handleFilterChange("egress_ip", event.target.value)}
                placeholder="IP / CIDR"
                style={NODE_FILTER_CONTROL_STYLE}
              />
            </div>

            <div style={NODE_FILTER_ITEM_STYLE}>
              <label htmlFor="node-status" style={{ fontSize: "0.75rem", color: "var(--text-secondary)" }}>
                {t("状态")}
              </label>
              <Select
                id="node-status"
                value={draftFilters.status}
                onChange={(event) => handleFilterChange("status", event.target.value)}
                style={NODE_FILTER_CONTROL_STYLE}
              >
                <option value="all">{t("全部")}</option>
                <option value="healthy">{t("健康")}</option>
                <option value="circuit_open">{t("熔断 / 待测")}</option>
                <option value="error">{t("错误")}</option>
                <option value="disabled">{t("禁用")}</option>
              </Select>
            </div>

            <div style={NODE_FILTER_ITEM_STYLE}>
              <label htmlFor="node-ip-type" style={{ fontSize: "0.75rem", color: "var(--text-secondary)" }}>
                {t("IP 类型")}
              </label>
              <Select
                id="node-ip-type"
                value={draftFilters.ip_type}
                onChange={(event) => handleFilterChange("ip_type", event.target.value)}
                style={NODE_FILTER_CONTROL_STYLE}
              >
                <option value="any">{t("全部")}</option>
                <option value="residential">{t("住宅 IP")}</option>
                <option value="hosting">{t("机房 IP")}</option>
              </Select>
            </div>

            <div style={NODE_FILTER_ITEM_STYLE}>
              <label htmlFor="node-native" style={{ fontSize: "0.75rem", color: "var(--text-secondary)" }}>
                {t("原生属性")}
              </label>
              <Select
                id="node-native"
                value={draftFilters.native}
                onChange={(event) => handleFilterChange("native", event.target.value)}
                style={NODE_FILTER_CONTROL_STYLE}
              >
                <option value="any">{t("全部")}</option>
                <option value="native">{t("原生 IP")}</option>
                <option value="broadcast">{t("广播 IP")}</option>
              </Select>
            </div>

            <div style={NODE_FILTER_ITEM_STYLE}>
              <label htmlFor="node-ipinfo-presence" style={{ fontSize: "0.75rem", color: "var(--text-secondary)" }}>
                {t("画像状态")}
              </label>
              <Select
                id="node-ipinfo-presence"
                value={draftFilters.ipinfo_presence}
                onChange={(event) => handleFilterChange("ipinfo_presence", event.target.value)}
                style={NODE_FILTER_CONTROL_STYLE}
              >
                <option value="all">{t("全部")}</option>
                <option value="with">{t("已探测")}</option>
                <option value="without">{t("未探测")}</option>
              </Select>
            </div>

            <div style={NODE_FILTER_ITEM_STYLE}>
              <label htmlFor="node-latency-ms" style={{ fontSize: "0.75rem", color: "var(--text-secondary)" }}>
                {t("延迟 (ms)")}
              </label>
              <div style={{ display: "flex", alignItems: "center", gap: "0.25rem" }}>
                <Input
                  id="node-latency-ms"
                  type="number"
                  min={0}
                  placeholder={t("最小")}
                  value={draftFilters.min_latency_ms}
                  onChange={(event) => handleFilterChange("min_latency_ms", event.target.value)}
                  style={NODE_FILTER_CONTROL_STYLE}
                  aria-label={t("最小参考延迟 (ms)")}
                />
                <span style={{ color: "var(--text-secondary)" }}>~</span>
                <Input
                  type="number"
                  min={0}
                  placeholder={t("最大")}
                  value={draftFilters.max_latency_ms}
                  onChange={(event) => handleFilterChange("max_latency_ms", event.target.value)}
                  style={NODE_FILTER_CONTROL_STYLE}
                  aria-label={t("最大参考延迟 (ms)")}
                />
              </div>
            </div>

            <div style={NODE_FILTER_ITEM_STYLE}>
              <label htmlFor="node-fraud-score" style={{ fontSize: "0.75rem", color: "var(--text-secondary)" }}>
                {t("风险分")}
              </label>
              <div style={{ display: "flex", alignItems: "center", gap: "0.25rem" }}>
                <Input
                  id="node-fraud-score"
                  type="number"
                  min={0}
                  max={100}
                  placeholder={t("最小")}
                  value={draftFilters.min_fraud_score}
                  onChange={(event) => handleFilterChange("min_fraud_score", event.target.value)}
                  style={NODE_FILTER_CONTROL_STYLE}
                  aria-label={t("最小风险分")}
                />
                <span style={{ color: "var(--text-secondary)" }}>~</span>
                <Input
                  type="number"
                  min={0}
                  max={100}
                  placeholder={t("最大")}
                  value={draftFilters.max_fraud_score}
                  onChange={(event) => handleFilterChange("max_fraud_score", event.target.value)}
                  style={NODE_FILTER_CONTROL_STYLE}
                  aria-label={t("最大风险分")}
                />
              </div>
            </div>

            <div style={NODE_FILTER_ITEM_STYLE}>
              <label htmlFor="node-asn" style={{ fontSize: "0.75rem", color: "var(--text-secondary)" }}>
                {t("ASN")}
              </label>
              <Input
                id="node-asn"
                value={draftFilters.asn}
                onChange={(event) => handleFilterChange("asn", event.target.value)}
                placeholder={t("如 132203 / !4134")}
                style={NODE_FILTER_CONTROL_STYLE}
              />
            </div>

            <div style={{ display: "flex", gap: "0.5rem", marginBottom: "0.125rem", marginLeft: "auto" }}>
              <Button size="sm" variant="secondary" onClick={refreshNodes} disabled={nodesQuery.isFetching} style={{ minHeight: "32px", height: "32px", padding: "0 0.75rem", display: "flex", alignItems: "center", gap: "0.25rem" }}>
                <RefreshCw size={16} className={nodesQuery.isFetching ? "spin" : undefined} />
                {t("刷新")}
              </Button>
              <Button size="sm" variant="secondary" onClick={resetFilters} style={{ minHeight: "32px", height: "32px", padding: "0 0.75rem", display: "flex", alignItems: "center", gap: "0.25rem" }}>
                <Eraser size={16} />
                {t("重置")}
              </Button>
            </div>
          </div>
        </div>
      </Card>

      <Card className="nodes-table-card platform-cards-container subscriptions-table-card">
        {nodesQuery.isLoading ? <p className="muted">{t("正在加载节点数据...")}</p> : null}

        {nodesQuery.isError ? (
          <div className="callout callout-error">
            <AlertTriangle size={14} />
            <span>{formatApiErrorMessage(nodesQuery.error, t)}</span>
          </div>
        ) : null}

        {!nodesQuery.isLoading && !nodes.length ? (
          <div className="empty-box">
            <Sparkles size={16} />
            <p>{t("没有匹配的节点")}</p>
          </div>
        ) : null}

        {nodes.length ? (
          <DataTable
            data={nodes}
            columns={nodeColumns}
            onRowClick={(node) => openDrawer(node.node_hash)}
            getRowId={(node) => node.node_hash}
          />
        ) : null}

        <OffsetPagination
          page={page}
          totalPages={totalPages}
          totalItems={nodesPage.total}
          pageSize={pageSize}
          pageSizeOptions={PAGE_SIZE_OPTIONS}
          onPageChange={setPage}
          onPageSizeChange={changePageSize}
        />
      </Card>

      {copyMenu ? (
        <div
          ref={copyMenuRef}
          className="node-copy-popover"
          role="menu"
          style={{ top: `${copyMenu.top}px`, left: `${copyMenu.left}px` }}
          onClick={(event) => event.stopPropagation()}
        >
          <div className="node-copy-popover-head">
            <span className="node-copy-popover-title" title={firstTag(copyMenu.node)}>
              {firstTag(copyMenu.node)}
            </span>
            {copyMenu.data?.protocol ? (
              <Badge variant="neutral">{copyMenu.data.protocol.toUpperCase()}</Badge>
            ) : copyMenu.node.warp_family ? (
              <Badge variant="neutral">WARP</Badge>
            ) : null}
          </div>

          {copyMenu.node.parent_hash ? (
            <>
              <p className="node-copy-popover-note">{t("WARP 托管出口不支持直接导出")}</p>
              <button
                type="button"
                role="menuitem"
                className="node-copy-popover-item"
                onClick={() => openDrawer(copyMenu.node.parent_hash!)}
              >
                <span className="node-copy-popover-item-left">
                  <ExternalLink size={14} />
                  <span>{t("查看父节点")}</span>
                </span>
              </button>
            </>
          ) : copyMenu.loading ? (
            <p className="node-copy-popover-note">{t("正在生成节点导出配置...")}</p>
          ) : copyMenu.error ? (
            <p className="node-copy-popover-note" style={{ color: "var(--danger)" }}>
              {copyMenu.error}
            </p>
          ) : copyMenu.data && !copyMenu.data.exportable ? (
            <p className="node-copy-popover-note">{t("当前节点不支持直接导出。")}</p>
          ) : copyMenu.data ? (
            <>
              {NODE_EXPORT_FORMATS.map((item) => {
                const available = Boolean(getExportContent(copyMenu.data, item.key));
                return (
                  <button
                    key={item.key}
                    type="button"
                    role="menuitem"
                    disabled={!available}
                    className="node-copy-popover-item"
                    onClick={() => void handleQuickCopyFormat(copyMenu.node, copyMenu.data!, item.key)}
                  >
                    <span className="node-copy-popover-item-left">
                      <Copy size={13} />
                      <span>{t("复制 {{format}}", { format: item.label })}</span>
                    </span>
                    {!available ? (
                      <span className="node-copy-popover-item-hint">{t("不支持")}</span>
                    ) : null}
                  </button>
                );
              })}
              <div className="node-copy-popover-divider" />
              <button
                type="button"
                role="menuitem"
                className="node-copy-popover-item"
                onClick={() => openDrawer(copyMenu.node.node_hash)}
              >
                <span className="node-copy-popover-item-left">
                  <ExternalLink size={13} />
                  <span>{t("查看详情与预览")}</span>
                </span>
              </button>
            </>
          ) : null}
        </div>
      ) : null}

      {drawerVisible ? (
        <div
          className="drawer-overlay"
          role="dialog"
          aria-modal="true"
          aria-label={
            detailNode
              ? t("节点详情 {{name}}", { name: firstTag(detailNode) })
              : t("节点详情 {{name}}", { name: selectedHash })
          }
          onClick={() => setDrawerOpen(false)}
        >
          <Card className="drawer-panel" onClick={(event) => event.stopPropagation()}>
            {!detailNode ? (
              <>
                <div className="drawer-header">
                  <div>
                    <h3>{selectedHash}</h3>
                  </div>
                  <div className="drawer-header-actions">
                    <Button
                      variant="ghost"
                      size="sm"
                      aria-label={t("关闭详情面板")}
                      onClick={() => setDrawerOpen(false)}
                    >
                      <X size={16} />
                    </Button>
                  </div>
                </div>
                {nodeDetailQuery.isError ? (
                  <div className="callout callout-error">
                    <AlertTriangle size={14} />
                    <span>{formatApiErrorMessage(nodeDetailQuery.error, t)}</span>
                  </div>
                ) : (
                  <p className="muted">{t("正在加载节点详情...")}</p>
                )}
              </>
            ) : (
              <>
            <div className="drawer-header">
              <div>
                <h3>{firstTag(detailNode)}</h3>
                <p>{detailNode.node_hash}</p>
                {detailNode.parent_hash ? (
                  <p style={{ overflowWrap: "anywhere" }}>
                    <Badge variant="neutral">WARP-{detailNode.warp_family}</Badge>
                    {" · "}{t("父节点")}: <code>{detailNode.parent_hash}</code>
                  </p>
                ) : null}
              </div>
              <div className="drawer-header-actions">
                <Button
                  variant="ghost"
                  size="sm"
                  aria-label={t("关闭详情面板")}
                  onClick={() => setDrawerOpen(false)}
                >
                  <X size={16} />
                </Button>
              </div>
            </div>

            <div className="platform-drawer-layout">
              <section className="platform-drawer-section">
                <div className="platform-drawer-section-head">
                  <h4>{t("节点状态")}</h4>
                  <p>{t("节点的网络出口、探测状态以及失败历史。")}</p>
                </div>

                <div className="stats-grid">
                  <div>
                    <span>{t("创建时间")}</span>
                    <p>{formatDateTime(detailNode.created_at)}</p>
                  </div>
                  <div>
                    <span>{t("连续失败")}</span>
                    <p>{!detailNode.has_outbound ? "-" : detailNode.failure_count}</p>
                  </div>
                  <div>
                    <span>{t("状态")}</span>
                    <div>
                      {(() => {
                        const status = getNodeDisplayStatus(detailNode);
                        return (
                          <div style={{ display: "flex", alignItems: "baseline", gap: "4px", flexWrap: "wrap" }}>
                            {status === "error" ? (
                              <Badge variant="danger">{t("错误")}</Badge>
                            ) : status === "disabled" ? (
                              <Badge variant="neutral">{t("禁用")}</Badge>
                            ) : status === "pending_test" ? (
                              <Badge variant="muted">{t("待测")}</Badge>
                            ) : status === "circuit_open" ? (
                              <Badge variant="warning">{t("熔断")}</Badge>
                            ) : (
                              <Badge variant="success">{t("健康")}</Badge>
                            )}
                            {(status === "circuit_open" || status === "pending_test") && detailNode.circuit_open_since ? (
                              <span
                                style={{
                                  fontSize: "11px",
                                  color: "var(--text-muted)",
                                  fontWeight: "normal",
                                }}
                              >
                                ({formatRelativeTime(detailNode.circuit_open_since)})
                              </span>
                            ) : null}
                          </div>
                        );
                      })()}
                    </div>
                  </div>
                  <div>
                    <span>{t("出口 / 区域")}</span>
                    <p>
                      {detailNode.egress_ip || "-"} / {regionToFlag(detailNode.region)}
                    </p>
                  </div>
                  <div>
                    <span>{t("参考延迟")}</span>
                    {(() => {
                      const latencyMs = displayableReferenceLatencyMs(detailNode);
                      if (latencyMs === null) {
                        return <p>-</p>;
                      }
                      return <p style={{ color: referenceLatencyColor(latencyMs) }}>{formatLatency(latencyMs)}</p>;
                    })()}
                  </div>
                  <div>
                    <span>{t("上次探测")}</span>
                    <p>{formatDateTime(detailNode.last_latency_probe_attempt || "")}</p>
                  </div>
                </div>

                {detailNode.last_error ? (
                  <div className="callout callout-error">{t("最近错误：{{message}}", { message: detailNode.last_error })}</div>
                ) : null}
              </section>

              <NodeExportPanel
                node={detailNode}
                exportData={nodeExportQuery.data}
                isLoading={nodeExportQuery.isLoading}
                isError={nodeExportQuery.isError}
                error={nodeExportQuery.error}
                preferredFormat={preferredExportFormat}
                onSelectFormat={handleSelectExportFormat}
                onCopySuccess={(format) =>
                  showToast("success", t("已复制 {{format}}", { format: exportFormatLabel(format) }))
                }
                onCopyError={(message) => showToast("error", message)}
                onInspectParent={(parentHash) => openDrawer(parentHash)}
              />

              <section className="platform-drawer-section">
                <div className="platform-drawer-section-head">
                  <h4>{t("IP 画像")}</h4>
                  <p>{t("来自 IPPure 的出口 IP 位置、ASN、风险系数与 IP 纯净度。")}</p>
                </div>
                {(() => {
                  const info = detailNode.ipinfo;
                  if (!info) {
                    return (
                      <p className="muted">
                        {t("暂无 IP 画像数据，可在下方触发探测。")}
                      </p>
                    );
                  }
                  const labels = ipPurityLabels(info, t);
                  const place = [info.city, info.region, info.country_code ? info.country_code.toUpperCase() : ""]
                    .filter(Boolean)
                    .join(", ");
                  return (
                    <div className="stats-grid">
                      <div>
                        <span>{t("IP 属性")}</span>
                        <div style={{ display: "flex", gap: "4px", flexWrap: "wrap" }}>
                          <Badge variant={riskLevelBadgeVariant(info.risk_level)}>
                            {labels.native} · {labels.usage}
                          </Badge>
                        </div>
                      </div>
                      <div>
                        <span>{t("风险系数")}</span>
                        <p style={{ color: riskScoreColor(info.fraud_score), fontWeight: 600 }}>
                          {info.fraud_score} / 100
                        </p>
                      </div>
                      <div>
                        <span>{t("ASN")}</span>
                        <p title={info.as_organization}>
                          AS{info.asn || "-"}
                          {info.as_organization ? ` · ${info.as_organization}` : ""}
                        </p>
                      </div>
                      <div>
                        <span>{t("位置")}</span>
                        <p>{place || "-"}</p>
                      </div>
                      <div>
                        <span>{t("时区")}</span>
                        <p>{info.timezone || "-"}</p>
                      </div>
                      <div>
                        <span>{t("坐标")}</span>
                        <p>
                          {info.latitude && info.longitude ? `${info.latitude}, ${info.longitude}` : "-"}
                        </p>
                      </div>
                      <div>
                        <span>{t("更新时间")}</span>
                        <p>{formatDateTime(info.updated_at || detailNode.last_ipinfo_probe_attempt || "")}</p>
                      </div>
                    </div>
                  );
                })()}
              </section>

              <section className="platform-drawer-section">
                <div className="platform-drawer-section-head">
                  <h4>{t("节点别名")}</h4>
                </div>
                {!detailNode.tags.length ? (
                  <p className="muted">{t("无节点名信息")}</p>
                ) : (
                  <div className="tag-list">
                    {detailNode.tags.map((tag) => (
                      <div key={`${tag.subscription_id}:${tag.tag}`} className="tag-item">
                        <p>{tag.tag}</p>
                        <span>{tag.subscription_name}</span>
                        <code>{tag.subscription_id}</code>
                      </div>
                    ))}
                  </div>
                )}
              </section>

              <section className="platform-drawer-section platform-ops-section">
                <div className="platform-drawer-section-head">
                  <h4>{t("运维操作")}</h4>
                </div>
                <div className="platform-ops-list">
                  <div className="platform-op-item">
                    <div className="platform-op-copy">
                      <h5>{t("出口探测")}</h5>
                      <p className="platform-op-hint">{t("检查节点当前出口 IP。")}</p>
                    </div>
                    <Button
                      variant="secondary"
                      onClick={() => void runProbeEgress(detailNode.node_hash)}
                      disabled={isProbePending(detailNode.node_hash, "egress")}
                    >
                      {isProbePending(detailNode.node_hash, "egress") ? t("探测中...") : t("触发出口探测")}
                    </Button>
                  </div>
                  <div className="platform-op-item">
                    <div className="platform-op-copy">
                      <h5>{t("延迟探测")}</h5>
                      <p className="platform-op-hint">{t("检测节点网络延迟。")}</p>
                    </div>
                    <Button
                      variant="secondary"
                      onClick={() => void runProbeLatency(detailNode.node_hash)}
                      disabled={isProbePending(detailNode.node_hash, "latency")}
                    >
                      {isProbePending(detailNode.node_hash, "latency") ? t("探测中...") : t("触发延迟探测")}
                    </Button>
                  </div>
                  <div className="platform-op-item">
                    <div className="platform-op-copy">
                      <h5>{t("IP 画像探测")}</h5>
                      <p className="platform-op-hint">
                        {t("通过节点访问 IPPure，获取出口 IP 的位置、ASN、风险系数与纯净度。")}
                      </p>
                    </div>
                    <Button
                      variant="secondary"
                      onClick={() => void runProbeIPInfo(detailNode.node_hash)}
                      disabled={isProbePending(detailNode.node_hash, "ipinfo")}
                    >
                      {isProbePending(detailNode.node_hash, "ipinfo") ? t("探测中...") : t("触发 IP 画像探测")}
                    </Button>
                  </div>
                </div>
              </section>
            </div>
              </>
            )}
          </Card>
        </div>
      ) : null}
    </section>
  );
}
