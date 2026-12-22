import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertTriangle,
  Camera,
  Check,
  ClipboardPaste,
  Copy,
  Download,
  ExternalLink,
  FileJson,
  Loader2,
  ShieldAlert,
  ShieldCheck,
  Sparkles,
  Terminal,
  Trash2,
  Upload,
  X,
  Zap,
} from 'lucide-react';
import {
  ImagePreprocessOptions,
  preprocessScoreboardImage,
} from '../ocr/imagePreprocess';
import { OcrLanguagePreset, recognizeScoreboardImage } from '../ocr/ocrEngine';
import {
  ingestPayloadToParsedScoreboard,
  loadSavedSummonerBindings,
  matchRowsToRoomPlayers,
  parseLcuJsonText,
  parseScoreboardOcrText,
  saveSummonerBindings,
} from '../ocr/scoreboardParser';
import {
  assistantGroupLabel,
  formatFactorPct,
  isPlaceholderSeatName,
} from '../sync/assistantSetup';
import {
  DetectedAugmentViolation,
  MappedPlayerImportRow,
  OcrColumnOrder,
} from '../ocr/types';
import { MatchOutcome, Player } from '../engine/types';
import { buildHexAramConnectUri, resolveLcuServerUrl } from '../sync/syncClient';
import { DownloadArtifactInfo, MatchIngestPayload } from '../sync/types';
import { copyTextToClipboard } from '../utils/clipboard';

export type AutoEntryTab = 'ocr' | 'lcu';

interface AutoEntryModalProps {
  open: boolean;
  initialTab: AutoEntryTab;
  initialIngest?: MatchIngestPayload | null;
  onClose: () => void;
  roomPlayers: Player[];
  liveRoomCode?: string;
  syncServerBaseUrl?: string;
  publicOrigin?: string | null;
  livePin?: string;
  pendingIngests: MatchIngestPayload[];
  downloadArtifacts?: DownloadArtifactInfo[];
  autoOpenOnIngest?: boolean;
  onToggleAutoOpenOnIngest?: (next: boolean) => void;
  onDismissIngest?: (ingestId: string) => void;
  onConfirmImport: (payload: {
    mappings: MappedPlayerImportRow[];
    matchOutcome: MatchOutcome | null;
    autoFlagBannedAugments: boolean;
    consumedIngestId?: string;
    renamePlaceholders?: boolean;
  }) => void;
}

const CROP_PRESETS: Array<{
  key: string;
  label: string;
  crop: Pick<
    ImagePreprocessOptions,
    'cropTop' | 'cropBottom' | 'cropLeft' | 'cropRight'
  >;
}> = [
  {
    key: 'full',
    label: '全图',
    crop: { cropTop: 0, cropBottom: 0, cropLeft: 0, cropRight: 0 },
  },
  {
    key: 'top_half',
    label: '上半区 (我方5人)',
    crop: { cropTop: 0.14, cropBottom: 0.44, cropLeft: 0.04, cropRight: 0.04 },
  },
  {
    key: 'bottom_half',
    label: '下半区 (敌方5人)',
    crop: { cropTop: 0.5, cropBottom: 0.08, cropLeft: 0.04, cropRight: 0.04 },
  },
  {
    key: 'center_table',
    label: '中段数据表',
    crop: { cropTop: 0.12, cropBottom: 0.12, cropLeft: 0.06, cropRight: 0.06 },
  },
];

const SAMPLE_OCR_TEXT = `胜利 极地大乱斗 18:42
炫神 14 / 7 / 18 15,800 54,820 28,000
龙神 11 / 9 / 22 14,900 49,315 31,000
阿伟 6 / 8 / 27 13,200 21,111 46,500
老陈 10 / 10 / 15 14,100 38,900 25,400
小胖 5 / 12 / 19 12,600 18,426 34,200`;

export const AutoEntryModal: React.FC<AutoEntryModalProps> = ({
  open,
  initialTab,
  initialIngest,
  onClose,
  roomPlayers,
  liveRoomCode,
  syncServerBaseUrl,
  publicOrigin,
  livePin,
  pendingIngests,
  downloadArtifacts = [],
  autoOpenOnIngest = true,
  onToggleAutoOpenOnIngest,
  onDismissIngest,
  onConfirmImport,
}) => {
  const [activeTab, setActiveTab] = useState<AutoEntryTab>(initialTab);

  // OCR state
  const [selectedFile, setSelectedFile] = useState<File | null>(null);
  const [preprocessedUrl, setPreprocessedUrl] = useState<string>('');
  const [wasInverted, setWasInverted] = useState(false);
  const [cropKey, setCropKey] = useState<string>('full');
  const [autoInvertDark, setAutoInvertDark] = useState(true);
  const [binarize, setBinarize] = useState(false);
  const [ocrLang, setOcrLang] = useState<OcrLanguagePreset>('chi_sim+eng');
  const [ocrRunning, setOcrRunning] = useState(false);
  const [ocrStatus, setOcrStatus] = useState('');
  const [ocrProgress, setOcrProgress] = useState(0);
  const [ocrConfidence, setOcrConfidence] = useState<number | null>(null);
  const [rawText, setRawText] = useState('');
  const [columnOrder, setColumnOrder] = useState<OcrColumnOrder>('auto_smart');

  // LCU offline JSON state
  const [lcuJsonInput, setLcuJsonInput] = useState('');
  const [activeIngestId, setActiveIngestId] = useState<string | undefined>(
    undefined
  );

  // Shared parsed mapping state
  const [matchOutcome, setMatchOutcome] = useState<MatchOutcome | null>(null);
  const [mappings, setMappings] = useState<MappedPlayerImportRow[]>([]);
  const [renamePlaceholders, setRenamePlaceholders] = useState(true);
  const [bannedAugments, setBannedAugments] = useState<
    DetectedAugmentViolation[]
  >([]);
  const [autoFlagBanned, setAutoFlagBanned] = useState(true);
  const [warnings, setWarnings] = useState<string[]>([]);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [copiedCmd, setCopiedCmd] = useState<string | null>(null);

  const roomPlayersRef = useRef<Player[]>(roomPlayers);
  useEffect(() => {
    roomPlayersRef.current = roomPlayers;
  }, [roomPlayers]);

  const loadIngestIntoReview = useCallback((ingest: MatchIngestPayload) => {
    const parsed = ingestPayloadToParsedScoreboard(ingest);
    setMatchOutcome(parsed.matchOutcome);
    setMappings(
      matchRowsToRoomPlayers(
        parsed.rows,
        roomPlayersRef.current,
        loadSavedSummonerBindings()
      )
    );
    setBannedAugments(parsed.detectedBannedAugments);
    setWarnings(parsed.warnings);
    setActiveIngestId(ingest.id);
    setErrorMsg(null);
  }, []);

  // Initialize only when opened or when a new initialIngest arrives — never wipe user edits on SSE roomPlayers updates
  useEffect(() => {
    if (!open) return;
    const timer = setTimeout(() => {
      setActiveTab(initialTab);
      setErrorMsg(null);
      if (initialIngest) {
        loadIngestIntoReview(initialIngest);
      } else if (initialTab === 'ocr') {
        setActiveIngestId(undefined);
      }
    }, 0);
    return () => clearTimeout(timer);
  }, [initialIngest, initialTab, loadIngestIntoReview, open]);

  // Preprocess image whenever file or preprocessing controls change
  useEffect(() => {
    if (!open || !selectedFile) return;
    let cancelled = false;
    const preset =
      CROP_PRESETS.find((c) => c.key === cropKey) ?? CROP_PRESETS[0];
    void preprocessScoreboardImage(selectedFile, {
      ...preset.crop,
      autoInvertDark,
      binarize,
      upscale: 2,
    })
      .then((res) => {
        if (!cancelled) {
          setPreprocessedUrl(res.dataUrl);
          setWasInverted(res.inverted);
          setErrorMsg(null);
        }
      })
      .catch((err) => {
        if (!cancelled) {
          setErrorMsg(
            err instanceof Error ? err.message : '图片预处理失败。'
          );
        }
      });
    return () => {
      cancelled = true;
    };
  }, [autoInvertDark, binarize, cropKey, open, selectedFile]);

  // Escape key to close modal
  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [onClose, open]);

  // Clipboard paste handler for Ctrl+V screenshots!
  useEffect(() => {
    if (!open) return;
    const handlePaste = (e: ClipboardEvent) => {
      const items = e.clipboardData?.items;
      if (!items) return;
      for (const item of Array.from(items)) {
        if (item.type.startsWith('image/')) {
          const blob = item.getAsFile();
          if (blob) {
            e.preventDefault();
            setActiveTab('ocr');
            setSelectedFile(blob);
            setErrorMsg(null);
            return;
          }
        }
      }
    };
    window.addEventListener('paste', handlePaste);
    return () => window.removeEventListener('paste', handlePaste);
  }, [open]);

  const applyParsedOcrText = useCallback(
    (text: string, order: OcrColumnOrder) => {
      const parsed = parseScoreboardOcrText(text, order);
      setMatchOutcome(parsed.matchOutcome);
      setMappings(
        matchRowsToRoomPlayers(
          parsed.rows,
          roomPlayers,
          loadSavedSummonerBindings()
        )
      );
      setBannedAugments(parsed.detectedBannedAugments);
      setWarnings(parsed.warnings);
      setActiveIngestId(undefined);
      setErrorMsg(null);
    },
    [roomPlayers]
  );

  const handleRunOcr = async () => {
    const source = preprocessedUrl || selectedFile;
    if (!source) {
      setErrorMsg('请先上传或 Ctrl+V 粘贴结算界面截图。');
      return;
    }
    setOcrRunning(true);
    setOcrProgress(0);
    setOcrStatus('正在启动浏览器 OCR 识别引擎...');
    setErrorMsg(null);

    try {
      const res = await recognizeScoreboardImage(source, {
        language: ocrLang,
        onProgress: (upd) => {
          setOcrStatus(upd.status);
          setOcrProgress(upd.progress);
        },
      });
      setRawText(res.text);
      setOcrConfidence(res.confidence);
      applyParsedOcrText(res.text, columnOrder);
    } catch (err) {
      setErrorMsg(
        `OCR 识别失败：${
          err instanceof Error ? err.message : String(err)
        }。若当前网络无法下载语言模型，可直接用系统/常用截图工具提取文字粘贴到下方文本框解析！`
      );
    } finally {
      setOcrRunning(false);
    }
  };

  const handleParseLcuJson = () => {
    const res = parseLcuJsonText(lcuJsonInput);
    if (!res.ok) {
      setErrorMsg(res.error);
      return;
    }
    setMatchOutcome(res.parsed.matchOutcome);
    setMappings(
      matchRowsToRoomPlayers(
        res.parsed.rows,
        roomPlayers,
        loadSavedSummonerBindings()
      )
    );
    setBannedAugments(res.parsed.detectedBannedAugments);
    setWarnings(res.parsed.warnings);
    setActiveIngestId(undefined);
    setErrorMsg(null);
  };

  const updateMappingRow = (
    rowId: string,
    patch: Partial<MappedPlayerImportRow>
  ) => {
    setMappings((prev) =>
      prev.map((row) => (row.rowId === rowId ? { ...row, ...patch } : row))
    );
  };

  const effectiveServerUrl = useMemo(
    () =>
      resolveLcuServerUrl({
        syncServerBaseUrl,
        publicOrigin,
        windowOrigin:
          typeof window !== 'undefined' ? window.location.origin : undefined,
        windowPort:
          typeof window !== 'undefined' ? window.location.port : undefined,
      }),
    [publicOrigin, syncServerBaseUrl]
  );

  const lcuWatchCmd = useMemo(() => {
    const code = liveRoomCode || '<你的房间码>';
    const pinPart = livePin ? ` --pin ${livePin}` : '';
    return `python companion/lcu_bridge.py --server ${effectiveServerUrl} --room ${code}${pinPart}`;
  }, [effectiveServerUrl, livePin, liveRoomCode]);

  const lcuDemoCmd = useMemo(() => {
    const code = liveRoomCode || '<你的房间码>';
    const pinPart = livePin ? ` --pin ${livePin}` : '';
    return `python companion/lcu_bridge.py --server ${effectiveServerUrl} --room ${code}${pinPart} --demo-push`;
  }, [effectiveServerUrl, livePin, liveRoomCode]);

  const primaryExeArtifact = useMemo(
    () =>
      downloadArtifacts.find((f) => f.filename.toLowerCase().endsWith('.exe')) ??
      null,
    [downloadArtifacts]
  );

  const exeDownloadUrl = useMemo(() => {
    const cleanBase = (syncServerBaseUrl || '').trim().replace(/\/+$/, '');
    const rel = primaryExeArtifact?.url || '/downloads/HexAramAssistant.exe';
    const verSuffix = primaryExeArtifact?.sha256
      ? `?v=${primaryExeArtifact.sha256.slice(0, 12)}`
      : '';
    return cleanBase ? `${cleanBase}${rel}${verSuffix}` : `${rel}${verSuffix}`;
  }, [primaryExeArtifact, syncServerBaseUrl]);

  const hexAramConnectUri = useMemo(() => {
    if (!liveRoomCode) return '';
    return buildHexAramConnectUri({
      serverUrl: effectiveServerUrl,
      roomCode: liveRoomCode,
      pin: livePin,
    });
  }, [effectiveServerUrl, livePin, liveRoomCode]);

  const copyCommand = async (key: string, cmd: string) => {
    const ok = await copyTextToClipboard(cmd);
    if (ok) {
      setCopiedCmd(key);
      setErrorMsg(null);
      setTimeout(() => setCopiedCmd((c) => (c === key ? null : c)), 1800);
    } else {
      setErrorMsg('自动复制失败，请手动选中命令复制。');
    }
  };

  const duplicateTargetIds = useMemo(() => {
    const counts = new Map<string, number>();
    for (const m of mappings) {
      if (!m.targetPlayerId) continue;
      counts.set(m.targetPlayerId, (counts.get(m.targetPlayerId) ?? 0) + 1);
    }
    const dups = new Set<string>();
    for (const [pid, count] of counts.entries()) {
      if (count > 1) dups.add(pid);
    }
    return dups;
  }, [mappings]);

  if (!open) return null;

  const uniqueMappedCount = new Set(
    mappings.map((m) => m.targetPlayerId).filter(Boolean)
  ).size;
  const hasDuplicateTargets = duplicateTargetIds.size > 0;

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/80 backdrop-blur-md p-2.5 sm:p-5 overscroll-contain"
      role="dialog"
      aria-modal="true"
      aria-label="自动录数扩展：截图 OCR 识别与 LCU 客户端推数"
    >
      <div className="w-full max-w-5xl max-h-[calc(100dvh-1.25rem)] sm:max-h-[90dvh] flex flex-col rounded-2xl surface-card border-[#d8b56c]/30 shadow-2xl overflow-hidden">
        {/* Header */}
        <div className="shrink-0 px-4 sm:px-5 py-3.5 sm:py-4 border-b border-white/[0.08] flex flex-wrap items-center justify-between gap-2.5 sm:gap-3 bg-[#11131a]/95">
          <div className="flex items-center gap-2.5">
            <Sparkles className="w-5 h-5 text-[#e5c886]" aria-hidden="true" />
            <div>
              <h2 className="text-sm sm:text-base font-semibold text-[#f5efe0]">
                自动录数扩展中心
              </h2>
              <p className="text-[11px] text-zinc-400">
                结算截图 OCR 识别 + Windows LCU 战绩推送 · 自动匹配队友一键填入
              </p>
            </div>
          </div>

          <div className="flex items-center justify-between gap-2 w-full sm:w-auto">
            <div className="inline-flex rounded-lg bg-[#0a0c11] p-0.5 border border-white/[0.08] text-[11px] sm:text-xs min-w-0 max-w-full overflow-x-auto no-scrollbar">
              <button
                type="button"
                onClick={() => setActiveTab('ocr')}
                className={`px-2 sm:px-3 py-1 rounded-md flex items-center gap-1 sm:gap-1.5 whitespace-nowrap transition-colors cursor-pointer ${
                  activeTab === 'ocr'
                    ? 'bg-[#d8b56c]/18 text-[#f5e3b3] font-semibold'
                    : 'text-zinc-400 hover:text-zinc-200'
                }`}
              >
                <Camera className="w-3.5 h-3.5 shrink-0" aria-hidden="true" />
                <span>
                  <span className="hidden sm:inline">结算</span>截图 OCR
                </span>
              </button>
              <button
                type="button"
                onClick={() => setActiveTab('lcu')}
                className={`px-2 sm:px-3 py-1 rounded-md flex items-center gap-1 sm:gap-1.5 whitespace-nowrap transition-colors cursor-pointer ${
                  activeTab === 'lcu'
                    ? 'bg-[#d8b56c]/18 text-[#f5e3b3] font-semibold'
                    : 'text-zinc-400 hover:text-zinc-200'
                }`}
              >
                <Zap className="w-3.5 h-3.5 shrink-0" aria-hidden="true" />
                <span>
                  <span className="hidden sm:inline">Windows </span>LCU 推数
                </span>
                {pendingIngests.length > 0 && (
                  <span className="px-1.5 rounded-full bg-emerald-500 text-slate-950 text-[10px] font-bold">
                    {pendingIngests.length}
                  </span>
                )}
              </button>
            </div>

            <button
              type="button"
              onClick={onClose}
              className="p-1.5 rounded-lg hover:bg-white/[0.06] text-zinc-400 hover:text-zinc-100 cursor-pointer shrink-0"
              aria-label="关闭自动录数面板"
            >
              <X className="w-5 h-5" />
            </button>
          </div>
        </div>

        <div className="flex-1 min-h-0 p-4 sm:p-5 space-y-4 overflow-y-auto overscroll-contain text-xs">
          {errorMsg && (
            <div className="px-3.5 py-2.5 rounded-xl bg-rose-500/15 border border-rose-500/40 text-rose-200 flex items-center gap-2">
              <AlertTriangle className="w-4 h-4 shrink-0" />
              <span>{errorMsg}</span>
            </div>
          )}

          {/* TAB 1: SCREENSHOT OCR */}
          {activeTab === 'ocr' && (
            <div className="space-y-4">
              <div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
                {/* Upload / Paste / Preprocess Controls */}
                <div className="p-3.5 rounded-xl surface-recessed space-y-3">
                  <div className="flex items-center justify-between">
                    <span className="font-bold text-[#e8cb8a]">
                      步骤 1：上传或 Ctrl+V 粘贴结算截图
                    </span>
                    <span className="text-[11px] text-zinc-500">
                      支持 Win+Shift+S / 系统截图直接粘贴
                    </span>
                  </div>

                  <label
                    onDragOver={(e) => e.preventDefault()}
                    onDrop={(e) => {
                      e.preventDefault();
                      const f = e.dataTransfer.files?.[0];
                      if (f && f.type.startsWith('image/')) {
                        setSelectedFile(f);
                      }
                    }}
                    className="flex flex-col items-center justify-center gap-2 p-4 rounded-xl border-2 border-dashed border-white/[0.12] hover:border-[#d8b56c]/35 bg-[#12151f] cursor-pointer transition-colors"
                  >
                    <Upload className="w-6 h-6 text-[#e8cb8a]" />
                    <div className="text-zinc-200 font-medium">
                      {selectedFile
                        ? `已载入：${selectedFile.name}`
                        : '点击选择截图 / 拖拽至此 / 直接按 Ctrl+V 粘贴'}
                    </div>
                    <input
                      type="file"
                      accept="image/*"
                      className="hidden"
                      onChange={(e) => {
                        const f = e.target.files?.[0];
                        if (f) setSelectedFile(f);
                      }}
                    />
                  </label>

                  {/* Preprocessing controls */}
                  <div className="space-y-2 pt-1">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="text-zinc-400">裁剪区域:</span>
                      {CROP_PRESETS.map((cp) => (
                        <button
                          key={cp.key}
                          type="button"
                          onClick={() => setCropKey(cp.key)}
                          className={`px-2 py-0.5 rounded-md border cursor-pointer ${
                            cropKey === cp.key
                              ? 'bg-[#d8b56c]/14 border-[#d8b56c]/35 text-[#e8cb8a]'
                              : 'surface-recessed text-zinc-400'
                          }`}
                        >
                          {cp.label}
                        </button>
                      ))}
                    </div>

                    <div className="flex flex-wrap items-center gap-4">
                      <label className="inline-flex items-center gap-1.5 cursor-pointer text-zinc-300">
                        <input
                          type="checkbox"
                          checked={autoInvertDark}
                          onChange={(e) => setAutoInvertDark(e.target.checked)}
                        />
                        暗色结算界面自动反色增强
                      </label>
                      <label className="inline-flex items-center gap-1.5 cursor-pointer text-zinc-300">
                        <input
                          type="checkbox"
                          checked={binarize}
                          onChange={(e) => setBinarize(e.target.checked)}
                        />
                        高对比度二值化
                      </label>
                      <select
                        value={ocrLang}
                        onChange={(e) =>
                          setOcrLang(e.target.value as OcrLanguagePreset)
                        }
                        className="px-2 py-1 rounded input-luxe"
                        aria-label="OCR 识别语言"
                      >
                        <option value="chi_sim+eng">中英混合 (国服推荐)</option>
                        <option value="eng">纯英文/数字 (极速)</option>
                      </select>
                    </div>
                  </div>

                  {preprocessedUrl && (
                    <div className="space-y-1">
                      <div className="text-[11px] text-zinc-400 flex items-center justify-between">
                        <span>
                          预处理预览 {wasInverted ? '(已自动反色增强)' : '(原亮色模式)'}
                        </span>
                        <button
                          type="button"
                          onClick={() => {
                            setSelectedFile(null);
                            setPreprocessedUrl('');
                          }}
                          className="text-rose-400 hover:text-rose-300 cursor-pointer"
                        >
                          清除图片
                        </button>
                      </div>
                      <img
                        src={preprocessedUrl}
                        alt="预处理后的结算截图"
                        className="w-full max-h-40 object-contain rounded-lg border border-white/[0.08] bg-black"
                      />
                    </div>
                  )}

                  <button
                    type="button"
                    disabled={ocrRunning || !selectedFile}
                    onClick={() => void handleRunOcr()}
                    className="w-full py-2 rounded-xl btn-gold disabled:opacity-40  font-bold flex items-center justify-center gap-2 cursor-pointer"
                  >
                    {ocrRunning ? (
                      <>
                        <Loader2 className="w-4 h-4 animate-spin" />
                        {ocrStatus} ({Math.round(ocrProgress * 100)}%)
                      </>
                    ) : (
                      <>
                        <Camera className="w-4 h-4" />
                        开始浏览器本地 OCR 识别
                      </>
                    )}
                  </button>
                </div>

                {/* Raw OCR text + offline paste fallback */}
                <div className="p-3.5 rounded-xl surface-recessed space-y-2.5 flex flex-col">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="font-bold text-[#e8cb8a] flex items-center gap-1.5">
                      <ClipboardPaste className="w-3.5 h-3.5" />
                      步骤 2：OCR 原始文本（也可直接粘贴截图识别文字）
                    </span>
                    <button
                      type="button"
                      onClick={() => {
                        setRawText(SAMPLE_OCR_TEXT);
                        applyParsedOcrText(SAMPLE_OCR_TEXT, columnOrder);
                      }}
                      className="px-2 py-0.5 rounded btn-ghost text-[#e8cb8a] cursor-pointer"
                    >
                      填入示例文本测试
                    </button>
                  </div>

                  <textarea
                    value={rawText}
                    onChange={(e) => setRawText(e.target.value)}
                    rows={7}
                    placeholder={
                      '浏览器 OCR 识别结果会自动填在这里；\n若离线或字库加载慢，也可直接用系统截图「提取文字」粘贴到这里一键解析！\n示例行：炫神 14/7/18 15,800 54,820 28,000'
                    }
                    className="w-full flex-1 px-3 py-2 rounded-lg input-luxe text-zinc-200 font-mono text-[11px] leading-relaxed"
                  />

                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-2">
                      <span className="text-zinc-400">数字列顺序:</span>
                      <select
                        value={columnOrder}
                        onChange={(e) => {
                          const nextOrder = e.target.value as OcrColumnOrder;
                          setColumnOrder(nextOrder);
                          if (rawText.trim()) {
                            applyParsedOcrText(rawText, nextOrder);
                          }
                        }}
                        className="px-2 py-1 rounded input-luxe"
                      >
                        <option value="auto_smart">智能识别 (推荐)</option>
                        <option value="gold_damage_taken">经济 · 伤害 · 承伤</option>
                        <option value="damage_taken_gold">伤害 · 承伤 · 经济</option>
                        <option value="damage_only">仅输出伤害面板 (单列)</option>
                      </select>
                      {ocrConfidence !== null && (
                        <span className="text-[11px] text-zinc-400">
                          置信度 {Math.round(ocrConfidence)}%
                        </span>
                      )}
                    </div>
                    <button
                      type="button"
                      disabled={!rawText.trim()}
                      onClick={() => applyParsedOcrText(rawText, columnOrder)}
                      className="px-3.5 py-1.5 rounded-lg btn-gold disabled:opacity-40  font-bold cursor-pointer"
                    >
                      解析战绩文本
                    </button>
                  </div>
                </div>
              </div>
            </div>
          )}

          {/* TAB 2: WINDOWS LCU COMPANION */}
          {activeTab === 'lcu' && (
            <div className="space-y-4">
              {/* Live incoming pushed matches */}
              <div className="p-3.5 rounded-xl surface-recessed border-emerald-400/25 space-y-2.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="font-bold text-emerald-300 flex items-center gap-1.5">
                    <Zap className="w-4 h-4 shrink-0" aria-hidden="true" />
                    实时收到的 Windows LCU 客户端推送战绩 ({pendingIngests.length} 局待处理)
                  </span>
                  {!liveRoomCode && (
                    <span className="text-[11px] text-[#e8cb8a]">
                      提示：先在顶部点「分享」开启云端房间，即可实时接收本机 LCU 推送！
                    </span>
                  )}
                </div>

                {pendingIngests.length === 0 ? (
                  <div className="text-zinc-500 py-2">
                    暂无待处理的战绩。电脑上开着桌面助手并绑定本桌时，总分会自动出现在「结算」；只有改用网页手记，才需要在这里逐局填入。
                  </div>
                ) : (
                  <div className="space-y-2">
                    {pendingIngests.map((ing) => (
                      <div
                        key={ing.id}
                        className={`p-3 rounded-xl border flex flex-wrap items-center justify-between gap-2 ${
                          activeIngestId === ing.id
                            ? 'bg-emerald-500/15 border-emerald-400/60'
                            : 'surface-recessed'
                        }`}
                      >
                        <div className="space-y-0.5">
                          <div className="flex flex-wrap items-center gap-2 font-semibold text-zinc-100">
                            <span>{ing.queueName}</span>
                            <span
                              className={`px-1.5 py-0.2 rounded text-[10px] ${
                                ing.matchOutcome === 'win'
                                  ? 'bg-emerald-500/20 text-emerald-300'
                                  : ing.matchOutcome === 'loss'
                                  ? 'bg-rose-500/20 text-rose-300'
                                  : 'bg-[#d8b56c]/14 text-[#e8cb8a]'
                              }`}
                            >
                              {ing.matchOutcome === 'win'
                                ? '赢局'
                                : ing.matchOutcome === 'loss'
                                ? '输局'
                                : '内战'}
                            </span>
                            <span className="text-zinc-400 font-normal">
                              {ing.players.length} 名玩家 ·{' '}
                              {Math.floor(ing.gameDurationSec / 60)}分
                              {ing.gameDurationSec % 60}秒
                            </span>
                            {ing.bannedAugmentsDetected.length > 0 && (
                              <span className="px-1.5 py-0.2 rounded bg-rose-500/25 text-rose-200 text-[10px]">
                                🚫 检出禁炸海克斯 ×{ing.bannedAugmentsDetected.length}
                              </span>
                            )}
                          </div>
                          <div className="text-[11px] text-zinc-400">
                            对局 ID: {ing.gameId || '-'} · 推送于{' '}
                            {new Date(ing.createdAt).toLocaleTimeString('zh-CN')}
                          </div>
                        </div>
                        <div className="flex items-center gap-2">
                          <button
                            type="button"
                            onClick={() => loadIngestIntoReview(ing)}
                            className="px-3 py-1.5 rounded-lg btn-gold font-bold cursor-pointer"
                          >
                            载入下方核对
                          </button>
                          {onDismissIngest && (
                            <button
                              type="button"
                              aria-label={`忽略 ${ing.queueName} 推送`}
                              onClick={() => onDismissIngest(ing.id)}
                              className="p-1.5 rounded-lg btn-ghost hover:bg-rose-500/18 hover:border-rose-400/35 text-rose-400 cursor-pointer"
                              title="忽略此局推送"
                            >
                              <Trash2 className="w-3.5 h-3.5" aria-hidden="true" />
                            </button>
                          )}
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </div>

              {/* Standalone Windows Desktop Assistant (HexBox-style 1-click download + hexaram:// bind) */}
              <div className="p-4 rounded-xl surface-hero border-[#d8b56c]/35 space-y-3">
                <div className="flex flex-col sm:flex-row sm:items-start sm:justify-between gap-3">
                  <div className="space-y-1 min-w-0 flex-1">
                    <div className="font-bold text-[#f5e3b3] text-sm flex flex-wrap items-center gap-1.5">
                      <Download className="w-4 h-4 text-[#e5c886] shrink-0" aria-hidden="true" />
                      <span>Windows 桌面助手（免安装单文件 · 零依赖开箱即用）</span>
                      {primaryExeArtifact?.version && (
                        <span className="px-2 py-0.5 rounded-full text-[10px] font-semibold bg-emerald-500/15 border border-emerald-400/35 text-emerald-300 tabular-nums">
                          v{primaryExeArtifact.version} · 支持自动更新
                        </span>
                      )}
                    </div>
                    <ol className="text-[11px] text-zinc-300 leading-relaxed list-decimal pl-4 space-y-0.5">
                      <li>下载 <code>HexAramAssistant.exe</code>，双击运行（免安装，先开着英雄联盟客户端；后续版本支持桌面一键自动更新）。</li>
                      <li>
                        点右边「一键拉起并绑定」；或在助手右上角「管理 → 云端多设备同步」填房号
                        {liveRoomCode ? <> <strong className="text-[#f5e3b3]">{liveRoomCode}</strong></> : null}。
                      </li>
                      <li>助手里选好 212 / 2+2 / 各自为战；每局打完，总分和清分方案自动出现在「结算」，不用逐局填。</li>
                    </ol>
                  </div>

                  <div className="flex flex-wrap items-center gap-2 min-w-0 max-w-full">
                    <a
                      href={exeDownloadUrl}
                      download={primaryExeArtifact?.filename || 'HexAramAssistant.exe'}
                      className="px-3.5 py-2 rounded-xl btn-gold font-bold inline-flex items-center gap-1.5 cursor-pointer"
                    >
                      <Download className="w-3.5 h-3.5" aria-hidden="true" />
                      下载 Windows 助手 (.exe)
                      {primaryExeArtifact && (
                        <span className="text-[10px] opacity-80 font-mono">
                          ({(primaryExeArtifact.size / (1024 * 1024)).toFixed(1)} MB)
                        </span>
                      )}
                    </a>
                    {hexAramConnectUri ? (
                      <a
                        href={hexAramConnectUri}
                        className="px-3 py-2 rounded-xl btn-ghost border-emerald-400/40 text-emerald-200 hover:bg-emerald-500/15 font-semibold inline-flex items-center gap-1.5 cursor-pointer"
                      >
                        <ExternalLink className="w-3.5 h-3.5" aria-hidden="true" />
                        一键拉起并绑定 {liveRoomCode}
                      </a>
                    ) : (
                      <span className="px-2.5 py-1.5 rounded-lg bg-white/[0.04] text-zinc-400 text-[11px]">
                        先创建/加入云端桌后可一键拉起绑定
                      </span>
                    )}
                  </div>
                </div>

                {primaryExeArtifact?.sha256 && (
                  <div className="flex flex-wrap items-center justify-between gap-2 px-2.5 py-1.5 rounded-lg bg-[#0a0c11]/80 border border-white/[0.07] text-[11px]">
                    <span className="text-zinc-400 font-mono break-all">
                      SHA-256: <span className="text-zinc-200">{primaryExeArtifact.sha256}</span>
                    </span>
                    <button
                      type="button"
                      onClick={() => void copyCommand('sha256', primaryExeArtifact.sha256)}
                      className="px-2 py-0.5 rounded btn-ghost text-zinc-300 inline-flex items-center gap-1 cursor-pointer shrink-0"
                    >
                      {copiedCmd === 'sha256' ? (
                        <Check className="w-3 h-3 text-emerald-400" />
                      ) : (
                        <Copy className="w-3 h-3" />
                      )}
                      复制校验码
                    </button>
                  </div>
                )}

                <div className="grid grid-cols-1 md:grid-cols-2 gap-2 text-[11px]">
                  <div className="px-3 py-2 rounded-lg bg-[#0d1017]/90 border border-emerald-400/20 text-zinc-300 space-y-0.5">
                    <div className="font-semibold text-emerald-300 flex items-center gap-1">
                      <ShieldCheck className="w-3.5 h-3.5 shrink-0" aria-hidden="true" />
                      本地只读技术边界与风险提示
                    </div>
                    <p className="text-zinc-400 leading-relaxed">
                      仅通过本机 <code>127.0.0.1</code> 只读接口（客户端本地 LCU + 官方 <code>127.0.0.1:2999</code>）读取当前登录账号的大乱斗公开数据，<strong>零侵入、不改动任何客户端文件、不查陌生人战绩</strong>；受游戏版本与安全机制更新影响，请充分了解后自行评估使用。
                    </p>
                  </div>
                  <div className="px-3 py-2 rounded-lg bg-[#0d1017]/90 border border-[#d8b56c]/20 text-zinc-300 space-y-0.5">
                    <div className="font-semibold text-[#e8cb8a]">
                      局中实时数据 vs 局末精准伤害说明
                    </div>
                    <p className="text-zinc-400 leading-relaxed">
                      官方 <code>127.0.0.1:2999</code> 实时接口局中提供 <strong>1F-5F 楼层、KDA、实时装备经济、复活倒计时与五杀</strong>，不公开局中累计伤害；对局结束瞬间自动从客户端本地只读接口 <strong>0 误差读取全员伤害与三禁海克斯</strong>并自动回填。
                    </p>
                  </div>
                </div>

                {onToggleAutoOpenOnIngest && (
                  <label className="inline-flex items-center gap-2 text-[11px] text-zinc-300 cursor-pointer pt-0.5">
                    <input
                      type="checkbox"
                      checked={autoOpenOnIngest}
                      onChange={(e) => onToggleAutoOpenOnIngest(e.target.checked)}
                    />
                    <span>局末收到桌面助手精准战绩推送时，自动弹出核对窗口（并记住召唤师 ID → 座位映射）</span>
                  </label>
                )}
              </div>

              {/* Developer-only alternatives: folded so newcomers only see the EXE */}
              <details className="rounded-xl surface-recessed">
                <summary className="px-3.5 py-2.5 cursor-pointer select-none text-[12px] font-semibold text-zinc-300">
                  高级（一般用不到）：Python 伴侣工具 / 离线粘贴战绩 JSON
                </summary>
                <div className="grid grid-cols-1 lg:grid-cols-2 gap-4 p-3.5 pt-1">
                  <div className="p-3.5 rounded-xl surface-recessed border-[#d8b56c]/25 space-y-2.5">
                    <div className="font-bold text-[#e8cb8a] flex items-center gap-1.5">
                      <Terminal className="w-4 h-4" />
                      Windows 本机 LCU 伴侣工具启动指南（零 pip 依赖）
                    </div>
                    <p className="text-[11px] text-zinc-400 leading-relaxed">
                      内置工具位于 <code className="text-[#e8cb8a]">companion/lcu_bridge.py</code>（亦可双击 <code className="text-[#e8cb8a]">companion/start_lcu_bridge.bat</code>）。采用<strong>双通道发现机制</strong>：优先读 <code>lockfile</code>，针对国服 WeGame 出现 0 字节 <code>lockfile</code> 时自动回退读取 <code>LeagueClientUx.exe</code> 命令行参数提取端口与 Token，无需管理员权限。
                    </p>

                    <div className="space-y-1.5">
                      <div className="text-[11px] text-zinc-400">
                        1. 持续监听模式（每局结束自动推数）：
                      </div>
                      <div className="flex items-center gap-1.5">
                        <code className="flex-1 px-2.5 py-1.5 rounded-lg surface-recessed text-[#e8cb8a] font-mono text-[11px] break-all">
                          {lcuWatchCmd}
                        </code>
                        <button
                          type="button"
                          onClick={() => void copyCommand('watch', lcuWatchCmd)}
                          className="px-2 py-1.5 rounded-lg btn-ghost text-zinc-200 cursor-pointer shrink-0"
                          title="复制启动命令"
                        >
                          {copiedCmd === 'watch' ? (
                            <Check className="w-3.5 h-3.5 text-emerald-400" />
                          ) : (
                            <Copy className="w-3.5 h-3.5" />
                          )}
                        </button>
                      </div>
                    </div>

                    <div className="space-y-1.5">
                      <div className="text-[11px] text-zinc-400">
                        2. 不开游戏直接测试推送链路（发送模拟大乱斗战绩）：
                      </div>
                      <div className="flex items-center gap-1.5">
                        <code className="flex-1 px-2.5 py-1.5 rounded-lg surface-recessed text-[#f2dfb0] font-mono text-[11px] break-all">
                          {lcuDemoCmd}
                        </code>
                        <button
                          type="button"
                          onClick={() => void copyCommand('demo', lcuDemoCmd)}
                          className="px-2 py-1.5 rounded-lg btn-ghost text-zinc-200 cursor-pointer shrink-0"
                          title="复制测试命令"
                        >
                          {copiedCmd === 'demo' ? (
                            <Check className="w-3.5 h-3.5 text-emerald-400" />
                          ) : (
                            <Copy className="w-3.5 h-3.5" />
                          )}
                        </button>
                      </div>
                    </div>
                  </div>

                  {/* Offline LCU JSON paste */}
                  <div className="p-3.5 rounded-xl surface-recessed space-y-2.5 flex flex-col">
                    <div className="font-bold text-zinc-200 flex items-center gap-1.5">
                      <FileJson className="w-4 h-4 text-[#e8cb8a]" />
                      纯离线备选：粘贴 / 导入 LCU 战绩 JSON
                    </div>
                    <p className="text-[11px] text-zinc-400">
                      若不启动后端同步服，可运行 <code>python companion/lcu_bridge.py --push-latest --dump-json match.json</code>，将生成的 JSON 粘贴于此直接导入（亦兼容原生 Riot LCU Match JSON）。
                    </p>
                    <textarea
                      value={lcuJsonInput}
                      onChange={(e) => setLcuJsonInput(e.target.value)}
                      rows={5}
                      placeholder='粘贴 {"players":[...]} 或 Riot LCU {"participants":[...]} JSON...'
                      className="w-full flex-1 px-3 py-2 rounded-lg input-luxe text-zinc-200 font-mono text-[11px]"
                    />
                    <div className="flex justify-end">
                      <button
                        type="button"
                        disabled={!lcuJsonInput.trim()}
                        onClick={handleParseLcuJson}
                        className="px-3.5 py-1.5 rounded-lg btn-gold disabled:opacity-40  font-bold cursor-pointer"
                      >
                        解析 LCU JSON
                      </button>
                    </div>
                  </div>
                </div>
              </details>
            </div>
          )}

          {/* Warnings */}
          {warnings.length > 0 && (
            <div className="px-3.5 py-2 rounded-xl bg-[#d8b56c]/16 border border-[#d8b56c]/38 text-[#f2dfb0] space-y-1">
              {warnings.map((w, i) => (
                <div key={i}>⚠️ {w}</div>
              ))}
            </div>
          )}

          {/* SHARED REVIEW & MAPPING TABLE */}
          {mappings.length > 0 && (
            <div className="p-4 rounded-xl surface-recessed border-emerald-400/25 space-y-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="font-bold text-emerald-300 text-sm">
                  步骤 3：核对识别数据 & 房内队友映射（已匹配 {uniqueMappedCount} /{' '}
                  {mappings.length} 人）
                </div>
                <div className="flex flex-wrap items-center gap-3">
                  <label className="inline-flex items-center gap-1.5">
                    <span className="text-zinc-400">识别胜负:</span>
                    <select
                      value={matchOutcome ?? ''}
                      onChange={(e) =>
                        setMatchOutcome(
                          (e.target.value || null) as MatchOutcome | null
                        )
                      }
                      className="px-2 py-1 rounded input-luxe text-zinc-100"
                    >
                      <option value="">保持当前设置</option>
                      <option value="win">🏆 赢局</option>
                      <option value="loss">💀 输局</option>
                      <option value="custom">⚔️ 内战/自定义</option>
                    </select>
                  </label>
                </div>
              </div>

              {bannedAugments.length > 0 && (
                <div className="p-2.5 rounded-lg bg-rose-500/15 border border-rose-500/40 text-rose-200 flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <ShieldAlert className="w-4 h-4 shrink-0" />
                    <span>
                      自动检出禁炸海克斯违约：
                      {bannedAugments
                        .map((b) => `${b.rawName || '未知'} → ${b.cnName}(${b.augmentId})`)
                        .join('、')}
                    </span>
                  </div>
                  <label className="inline-flex items-center gap-1.5 cursor-pointer font-semibold">
                    <input
                      type="checkbox"
                      checked={autoFlagBanned}
                      onChange={(e) => setAutoFlagBanned(e.target.checked)}
                    />
                    填入时自动追加禁炸规则扣分
                  </label>
                </div>
              )}

              {hasDuplicateTargets && (
                <div className="px-3 py-2 rounded-lg bg-rose-500/15 border border-rose-500/45 text-rose-200 flex items-center gap-2">
                  <AlertTriangle className="w-4 h-4 shrink-0" />
                  <span>
                    存在重复映射的房内队友（下方红框标出），请将多余行改选为其他队友或「忽略此行」后再确认填入。
                  </span>
                </div>
              )}

              <div className="overflow-x-auto">
                <table className="w-full text-left border-collapse text-xs">
                  <thead>
                    <tr className="border-b border-white/[0.08] text-zinc-400">
                      <th className="py-1.5 pr-2">识别来源昵称</th>
                      <th className="py-1.5 px-2">映射到本桌队友</th>
                      <th className="py-1.5 px-1 text-center">K / D / A</th>
                      <th className="py-1.5 px-1">对英雄伤害</th>
                      <th className="py-1.5 px-1">承伤</th>
                      <th className="py-1.5 px-1">经济</th>
                      <th className="py-1.5 px-1">治疗</th>
                      <th className="py-1.5 px-1">五杀</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-white/[0.06]">
                    {mappings.map((row) => {
                      const isDupTarget =
                        Boolean(row.targetPlayerId) &&
                        duplicateTargetIds.has(row.targetPlayerId);
                      return (
                      <tr key={row.rowId} className="hover:bg-[#12151f]">
                        <td className="py-1.5 pr-2 whitespace-nowrap">
                          <div className="font-medium text-zinc-200 flex items-center gap-1.5">
                            {row.floor && (
                              <span className="px-1.5 py-0.2 rounded bg-[#d8b56c]/18 text-[#e5c886] text-[10px] font-bold">
                                {row.floor}F
                              </span>
                            )}
                            <span>{row.sourceName}</span>
                            {row.championName && (
                              <span className="text-[10px] text-zinc-400 font-normal">
                                ({row.championName})
                              </span>
                            )}
                            {row.assistantGroup && !row.excluded && (
                              <span
                                className="px-1.5 py-0.2 rounded bg-emerald-500/15 text-emerald-200 text-[10px] font-bold"
                                title="电脑助手本局的分组"
                              >
                                {assistantGroupLabel(
                                  row.assistantGroup,
                                  row.assistantGroupMultiplier ??
                                    (row.assistantGroup === 'A' ||
                                    row.assistantGroup === 'B' ||
                                    row.assistantGroup === 'C'
                                      ? mappings.filter(
                                          (r) => !r.excluded && r.assistantGroup === row.assistantGroup
                                        ).length === 1
                                        ? 2
                                        : 1
                                      : 1)
                                )}
                              </span>
                            )}
                            {row.excluded && (
                              <span
                                className="px-1.5 py-0.2 rounded bg-white/[0.06] text-zinc-400 text-[10px] font-bold"
                                title="电脑助手里标记为路人，不计入"
                              >
                                路人·不计
                              </span>
                            )}
                          </div>
                          {(row.displayName || (row.assistantFactorPct && row.assistantFactorPct !== 100)) && (
                            <span className="block text-[10px] text-[#e5c886]">
                              {row.displayName ? `助手昵称：${row.displayName}` : ''}
                              {row.displayName && row.assistantFactorPct && row.assistantFactorPct !== 100 ? ' · ' : ''}
                              {row.assistantFactorPct && row.assistantFactorPct !== 100
                                ? `个人系数 ×${formatFactorPct(row.assistantFactorPct)}`
                                : ''}
                            </span>
                          )}
                          {row.matchScore >= 0.45 && (
                            <span className="text-[10px] text-emerald-400">
                              {row.matchScore >= 0.99
                                ? '已记住 / 精准匹配'
                                : `昵称匹配 ${Math.round(row.matchScore * 100)}%`}
                            </span>
                          )}
                        </td>
                        <td className="py-1.5 px-2">
                          <select
                            value={row.targetPlayerId}
                            onChange={(e) =>
                              updateMappingRow(row.rowId, {
                                targetPlayerId: e.target.value,
                              })
                            }
                            aria-label={`映射 ${row.sourceName}`}
                            className={`px-2 py-1 rounded bg-[#12151f] border ${
                              isDupTarget
                                ? 'border-rose-500 text-rose-200'
                                : 'border-white/[0.12] text-[#f2dfb0]'
                            }`}
                          >
                            <option value="">-- 忽略此行 --</option>
                            {roomPlayers.map((p) => (
                              <option key={p.id} value={p.id}>
                                {p.seat}F · {p.name}
                                {!p.active ? ' [已下桌]' : ''}
                              </option>
                            ))}
                          </select>
                        </td>
                        <td className="py-1.5 px-1 whitespace-nowrap">
                          <div className="inline-flex items-center gap-1">
                            <input
                              type="number"
                              min={0}
                              value={row.kills}
                              onChange={(e) =>
                                updateMappingRow(row.rowId, {
                                  kills: Math.max(0, Number(e.target.value) || 0),
                                })
                              }
                              className="w-10 px-1 py-0.5 rounded input-luxe text-center tabular-nums"
                              aria-label="击杀"
                            />
                            <span className="text-zinc-500">/</span>
                            <input
                              type="number"
                              min={0}
                              value={row.deaths}
                              onChange={(e) =>
                                updateMappingRow(row.rowId, {
                                  deaths: Math.max(0, Number(e.target.value) || 0),
                                })
                              }
                              className="w-10 px-1 py-0.5 rounded input-luxe text-center tabular-nums"
                              aria-label="阵亡"
                            />
                            <span className="text-zinc-500">/</span>
                            <input
                              type="number"
                              min={0}
                              value={row.assists}
                              onChange={(e) =>
                                updateMappingRow(row.rowId, {
                                  assists: Math.max(0, Number(e.target.value) || 0),
                                })
                              }
                              className="w-10 px-1 py-0.5 rounded input-luxe text-center tabular-nums"
                              aria-label="助攻"
                            />
                          </div>
                        </td>
                        <td className="py-1.5 px-1">
                          <input
                            type="number"
                            min={0}
                            value={row.damage}
                            onChange={(e) =>
                              updateMappingRow(row.rowId, {
                                damage: Math.max(0, Number(e.target.value) || 0),
                              })
                            }
                            className="w-24 px-2 py-0.5 rounded input-luxe border-[#d8b56c]/40 text-[#e8cb8a] font-semibold tabular-nums"
                            aria-label="输出伤害"
                          />
                        </td>
                        <td className="py-1.5 px-1">
                          <input
                            type="number"
                            min={0}
                            value={row.damageTaken}
                            onChange={(e) =>
                              updateMappingRow(row.rowId, {
                                damageTaken: Math.max(
                                  0,
                                  Number(e.target.value) || 0
                                ),
                              })
                            }
                            className="w-20 px-1.5 py-0.5 rounded input-luxe tabular-nums"
                            aria-label="承伤"
                          />
                        </td>
                        <td className="py-1.5 px-1">
                          <input
                            type="number"
                            min={0}
                            value={row.gold}
                            onChange={(e) =>
                              updateMappingRow(row.rowId, {
                                gold: Math.max(0, Number(e.target.value) || 0),
                              })
                            }
                            className="w-20 px-1.5 py-0.5 rounded input-luxe tabular-nums"
                            aria-label="经济"
                          />
                        </td>
                        <td className="py-1.5 px-1">
                          <input
                            type="number"
                            min={0}
                            value={row.healing}
                            onChange={(e) =>
                              updateMappingRow(row.rowId, {
                                healing: Math.max(0, Number(e.target.value) || 0),
                              })
                            }
                            className="w-16 px-1.5 py-0.5 rounded input-luxe text-emerald-200 tabular-nums"
                            aria-label="治疗量"
                          />
                        </td>
                        <td className="py-1.5 px-1">
                          <input
                            type="number"
                            min={0}
                            max={5}
                            value={row.pentakills}
                            onChange={(e) =>
                              updateMappingRow(row.rowId, {
                                pentakills: Math.max(
                                  0,
                                  Number(e.target.value) || 0
                                ),
                              })
                            }
                            className="w-12 px-1 py-0.5 rounded input-luxe text-center tabular-nums"
                            aria-label="五杀次数"
                          />
                        </td>
                      </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>

              {(() => {
                const roomById = new Map(roomPlayers.map((p) => [p.id, p]));
                const placeholderRenameCount = mappings.filter((row) => {
                  if (!row.targetPlayerId) return false;
                  const target = roomById.get(row.targetPlayerId);
                  if (!target || !isPlaceholderSeatName(target.name)) return false;
                  const clean = (row.displayName || row.sourceName.split('#')[0]).trim();
                  return Boolean(clean) && !isPlaceholderSeatName(clean);
                }).length;
                if (placeholderRenameCount === 0) return null;
                return (
                  <label className="flex items-center gap-2 px-3 py-2 rounded-xl bg-emerald-500/10 border border-emerald-400/35 text-emerald-100 text-[11px] cursor-pointer">
                    <input
                      type="checkbox"
                      checked={renamePlaceholders}
                      onChange={(e) => setRenamePlaceholders(e.target.checked)}
                      className="accent-emerald-400"
                    />
                    <span>
                      自动把默认占位席位名（如 1楼·大飞）替换为本次真实召唤师昵称（共{' '}
                      <strong>{placeholderRenameCount}</strong> 席，方便后续每局自动匹配）
                    </span>
                  </label>
                );
              })()}

              <div className="flex items-center justify-end gap-2 pt-2 border-t border-white/[0.08]">
                <button
                  type="button"
                  onClick={() => {
                    setMappings([]);
                    setBannedAugments([]);
                    setWarnings([]);
                    setErrorMsg(null);
                    setActiveIngestId(undefined);
                  }}
                  className="px-3 py-1.5 rounded-lg btn-ghost text-zinc-300 cursor-pointer"
                >
                  清空重来
                </button>
                <button
                  type="button"
                  disabled={uniqueMappedCount === 0 || hasDuplicateTargets}
                  onClick={() => {
                    saveSummonerBindings(mappings);
                    onConfirmImport({
                      mappings,
                      matchOutcome,
                      autoFlagBannedAugments: autoFlagBanned,
                      consumedIngestId: activeIngestId,
                      renamePlaceholders,
                    });
                    setMappings([]);
                    setBannedAugments([]);
                    setWarnings([]);
                    setActiveIngestId(undefined);
                    onClose();
                  }}
                  className="px-4 py-1.5 rounded-lg btn-gold disabled:opacity-40  font-bold cursor-pointer"
                >
                  ✓ 确认填入本局 ({uniqueMappedCount} 名队友)
                </button>
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  );
};
