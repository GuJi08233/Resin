import type { NodeExport, NodeExportFormat } from "./types";

export const NODE_EXPORT_FORMATS: ReadonlyArray<{
  key: NodeExportFormat;
  label: string;
  hint: string;
}> = [
  { key: "uri", label: "URI", hint: "vless:// · vmess:// · ss:// ..." },
  { key: "clash_yaml", label: "Clash YAML", hint: "Mihomo / Clash" },
  { key: "base64", label: "Base64", hint: "Base64 URI" },
  { key: "singbox_json", label: "sing-box JSON", hint: "Outbound JSON" },
];

const EXPORT_FORMAT_STORAGE_KEY = "resin.webui.node-export-format";

export function readPreferredExportFormat(): NodeExportFormat {
  try {
    const saved = window.localStorage.getItem(EXPORT_FORMAT_STORAGE_KEY);
    if (saved === "uri" || saved === "clash_yaml" || saved === "base64" || saved === "singbox_json") {
      return saved;
    }
  } catch {
    // Ignore storage errors.
  }
  return "uri";
}

export function savePreferredExportFormat(format: NodeExportFormat): void {
  try {
    window.localStorage.setItem(EXPORT_FORMAT_STORAGE_KEY, format);
  } catch {
    // Ignore storage errors.
  }
}

export function exportFormatLabel(format: NodeExportFormat): string {
  return NODE_EXPORT_FORMATS.find((item) => item.key === format)?.label ?? format;
}

export function getExportContent(data: NodeExport | undefined, format: NodeExportFormat): string {
  if (!data || !data.exportable) {
    return "";
  }
  switch (format) {
    case "uri":
      return data.uri ?? "";
    case "clash_yaml":
      return data.clash_yaml ?? "";
    case "base64":
      return data.base64 ?? "";
    case "singbox_json":
      return data.singbox_json ?? "";
  }
}

export function resolveActiveExportFormat(
  data: NodeExport | undefined,
  preferred: NodeExportFormat,
): NodeExportFormat {
  if (!data || !data.exportable) {
    return preferred;
  }
  if (getExportContent(data, preferred)) {
    return preferred;
  }
  for (const item of NODE_EXPORT_FORMATS) {
    if (getExportContent(data, item.key)) {
      return item.key;
    }
  }
  return preferred;
}
