import React, { useEffect } from 'react';
import { ExternalLink, ShieldCheck, X } from 'lucide-react';

export const DISCLAIMER_VERSION = '2026-04-v1';
export const DISCLAIMER_STORAGE_KEY = 'hex_aram_disclaimer_accepted_v1';
export const DISCLAIMER_DOC_URL =
  'https://github.com/ekko030120/hex-aram-ledger/blob/main/DISCLAIMER.md';

interface DisclaimerModalProps {
  open: boolean;
  canDismiss: boolean;
  onAccept: () => void;
  onClose?: () => void;
}

export const DisclaimerModal: React.FC<DisclaimerModalProps> = ({
  open,
  canDismiss,
  onAccept,
  onClose,
}) => {
  useEffect(() => {
    if (!open || !canDismiss || !onClose) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, canDismiss, onClose]);

  if (!open) return null;

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 backdrop-blur-sm p-4"
      role="dialog"
      aria-modal="true"
      aria-labelledby="disclaimer-modal-title"
      onClick={(e) => {
        if (e.target === e.currentTarget && canDismiss && onClose) {
          onClose();
        }
      }}
    >
      <div className="w-full max-w-xl max-h-[90vh] overflow-y-auto rounded-2xl surface-hero border border-[#d8b56c]/35 p-5 sm:p-6 space-y-4 shadow-2xl text-xs">
        <div className="flex items-center justify-between gap-3">
          <div className="flex items-center gap-2">
            <ShieldCheck className="w-5 h-5 text-[#e8cb8a] shrink-0" aria-hidden="true" />
            <h2
              id="disclaimer-modal-title"
              className="text-base font-bold text-[#f5efe0]"
            >
              使用前须知与免责声明
            </h2>
          </div>
          {canDismiss && onClose && (
            <button
              type="button"
              onClick={onClose}
              aria-label="关闭免责声明弹窗"
              className="p-1.5 rounded-lg hover:bg-white/[0.06] text-zinc-400 hover:text-zinc-100 cursor-pointer"
            >
              <X className="w-4 h-4" aria-hidden="true" />
            </button>
          )}
        </div>

        <div className="space-y-2.5 text-zinc-300 leading-relaxed">
          <p>
            欢迎使用本开源大乱斗伤害统计与牧场算分工具。开始使用前，请仔细阅读以下重要说明：
          </p>
          <p>
            1. <strong className="text-[#f5efe0]">纯虚拟数据统计</strong>：本软件仅用于《英雄联盟》大乱斗对局伤害统计与好友间纯虚拟趣味计分，
            <strong className="text-[#f2dfb0]">
              全部数值与分值均为纯虚拟统计符号，不具备任何现实财产属性
            </strong>
            。
          </p>
          <p>
            2. <strong className="text-[#f5efe0]">非官方与技术边界</strong>：本项目为 MIT 免费开源社区工具，与 Riot Games 及腾讯游戏无官方关联。桌面端仅调用本机{' '}
            <code className="text-[#e8cb8a]">127.0.0.1</code> 只读接口（客户端本地 LCU + 官方{' '}
            <code className="text-[#e8cb8a]">127.0.0.1:2999</code>），零侵入且不改动客户端文件，
            <strong className="text-[#f2dfb0]">
              但无法就未来游戏版本或安全机制更新作绝对兼容或零风险保证
            </strong>
            。
          </p>
          <p>
            3. <strong className="text-[#f5efe0]">合法合规与责任自担</strong>：请严格遵守所在地区法律法规及《英雄联盟》用户协议，勿在在线房间名称、昵称或备注中输入违规及个人敏感信息（在线房默认活跃 14 天 / 归档 7 天自动清理）。
            <strong className="text-[#f2dfb0]">
              本软件按“按原样（AS IS）”提供，因不当使用、恶意滥用、违反相关规定或第三方擅自修改分发引发的一切风险与法律责任，均由对应使用者或分发者自行承担。
            </strong>
          </p>
          <p className="text-[11px] text-zinc-500 pt-2 border-t border-white/[0.08]">
            Not endorsed by Riot Games. League of Legends and Riot Games are
            trademarks or registered trademarks of Riot Games, Inc.
          </p>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-3 pt-1">
          <a
            href={DISCLAIMER_DOC_URL}
            target="_blank"
            rel="noopener noreferrer"
            className="inline-flex items-center gap-1 text-[#e8cb8a] hover:underline"
          >
            查看完整开源协议与免责声明
            <ExternalLink className="w-3.5 h-3.5" aria-hidden="true" />
          </a>
          <button
            type="button"
            onClick={onAccept}
            className="px-4 py-2 rounded-xl btn-gold font-bold text-xs cursor-pointer"
          >
            {canDismiss ? '我已知晓' : '我已阅读并同意，继续使用'}
          </button>
        </div>
      </div>
    </div>
  );
};
