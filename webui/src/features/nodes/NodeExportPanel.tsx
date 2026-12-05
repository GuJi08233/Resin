import { AlertTriangle, Check, Copy, ExternalLink, Info } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Badge } from "../../components/ui/Badge";
import { Button } from "../../components/ui/Button";
import { useI18n } from "../../i18n";
import { copyTextToClipboard } from "../../lib/clipboard";
import { formatApiErrorMessage } from "../../lib/error-message";
import { getExportContent, NODE_EXPORT_FORMATS, resolveActiveExportFormat } from "./export-utils";
import type { NodeExport, NodeExportFormat, NodeSummary } from "./types";

type NodeExportPanelProps = {
  node: NodeSummary;
  exportData?: NodeExport;
  isLoading: boolean;
  isError: boolean;
  error: unknown;
  preferredFormat: NodeExportFormat;
  onSelectFormat: (format: NodeExportFormat) => void;
  onCopySuccess: (format: NodeExportFormat) => void;
  onCopyError: (message: string) => void;
  onInspectParent?: (parentHash: string) => void;
};

export function NodeExportPanel({
  node,
  exportData,
  isLoading,
  isError,
  error,
  preferredFormat,
  onSelectFormat,
  onCopySuccess,
  onCopyError,
  onInspectParent,
}: NodeExportPanelProps) {
  const { t } = useI18n();
  const [copiedFormat, setCopiedFormat] = useState<NodeExportFormat | null>(null);
  const timerRef = useRef<number | null>(null);

  useEffect(() => {
    return () => {
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current);
      }
    };
  }, []);

  const activeFormat = resolveActiveExportFormat(exportData, preferredFormat);
  const content = getExportContent(exportData, activeFormat);
  const isSingleLineFormat = activeFormat === "uri" || activeFormat === "base64";

  const handleCopy = async () => {
    if (!content) {
      return;
    }
    try {
      await copyTextToClipboard(content);
      setCopiedFormat(activeFormat);
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current);
      }
      timerRef.current = window.setTimeout(() => {
        setCopiedFormat(null);
      }, 1500);
      onCopySuccess(activeFormat);
    } catch {
      onCopyError(t("复制失败，请手动选中内容复制"));
    }
  };

  return (
    <section className="platform-drawer-section">
      <div className="platform-drawer-section-head node-export-head">
        <div className="node-export-title-row">
          <h4>{t("导出配置")}</h4>
          {exportData?.protocol ? (
            <Badge variant="neutral">{exportData.protocol.toUpperCase()}</Badge>
          ) : null}
        </div>
        <p>{t("复制单个节点配置到本地客户端（Clash / v2rayN / Shadowrocket / sing-box）临时使用。")}</p>
      </div>

      {node.parent_hash ? (
        <div className="node-export-warp-note">
          <div className="node-export-warp-note-copy">
            <Info size={15} />
            <span>
              {t("WARP 托管出口为 Resin 内部动态节点，不支持直接导出为独立代理配置，可改为查看并导出其父节点。")}
            </span>
          </div>
          {onInspectParent ? (
            <Button
              size="sm"
              variant="secondary"
              onClick={() => onInspectParent(node.parent_hash!)}
            >
              <ExternalLink size={14} />
              {t("查看父节点")}
            </Button>
          ) : null}
        </div>
      ) : isLoading ? (
        <p className="muted">{t("正在生成节点导出配置...")}</p>
      ) : isError ? (
        <div className="callout callout-error">
          <AlertTriangle size={14} />
          <span>{formatApiErrorMessage(error, t)}</span>
        </div>
      ) : exportData && !exportData.exportable ? (
        <div className="callout callout-info">
          <Info size={14} />
          <span>{t("当前节点不支持直接导出。")}</span>
        </div>
      ) : exportData ? (
        <div className="node-export-box">
          <div className="node-export-toolbar">
            <div className="node-export-tabs" role="tablist" aria-label={t("导出格式")}>
              {NODE_EXPORT_FORMATS.map((item) => {
                const available = Boolean(getExportContent(exportData, item.key));
                const active = activeFormat === item.key;
                return (
                  <button
                    key={item.key}
                    type="button"
                    role="tab"
                    aria-selected={active}
                    disabled={!available}
                    className={`node-export-tab${active ? " active" : ""}`}
                    title={
                      available
                        ? item.hint
                        : t("当前协议不支持 {{format}} 导出", { format: item.label })
                    }
                    onClick={() => onSelectFormat(item.key)}
                  >
                    {item.label}
                  </button>
                );
              })}
            </div>
            <Button
              size="sm"
              variant="secondary"
              disabled={!content}
              onClick={() => void handleCopy()}
              className="node-export-copy-btn"
            >
              {copiedFormat === activeFormat ? <Check size={14} /> : <Copy size={14} />}
              {copiedFormat === activeFormat ? t("已复制") : t("复制")}
            </Button>
          </div>

          {content ? (
            <pre
              className={`node-export-code${isSingleLineFormat ? " node-export-code-wrap" : ""}`}
            >
              <code>{content}</code>
            </pre>
          ) : (
            <p className="muted">{t("当前协议不支持此导出格式。")}</p>
          )}
        </div>
      ) : null}
    </section>
  );
}
