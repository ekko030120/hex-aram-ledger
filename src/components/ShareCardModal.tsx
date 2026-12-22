import React, { useEffect, useState } from 'react';
import { Download, X } from 'lucide-react';

interface ShareCardModalProps {
  /** 把战报画到这张画布上 */
  draw: (canvas: HTMLCanvasElement) => void;
  /** 保存时的文件名，不含扩展名 */
  fileName: string;
  onClose: () => void;
}

/** 战报图预览：电脑上点保存，手机上长按图片保存或转发。 */
export const ShareCardModal: React.FC<ShareCardModalProps> = ({ draw, fileName, onClose }) => {
  const [imageUrl, setImageUrl] = useState('');

  useEffect(() => {
    const canvas = document.createElement('canvas');
    draw(canvas);
    const timer = setTimeout(() => {
      try {
        setImageUrl(canvas.toDataURL('image/png'));
      } catch {
        setImageUrl('');
      }
    }, 0);
    return () => clearTimeout(timer);
  }, [draw]);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [onClose]);

  const handleDownload = () => {
    if (!imageUrl) return;
    const link = document.createElement('a');
    link.download = `${fileName}.png`;
    link.href = imageUrl;
    link.click();
  };

  return (
    <div
      className="fixed inset-0 z-50 bg-black/80 backdrop-blur-sm flex items-center justify-center p-3 sm:p-4 overscroll-contain"
      role="dialog"
      aria-modal="true"
      aria-label="高清结算卡片图预览"
    >
      <div className="w-full max-w-4xl max-h-[calc(100dvh-1.5rem)] sm:max-h-[90dvh] flex flex-col rounded-2xl surface-card border-[#d8b56c]/35 overflow-hidden">
        <div className="shrink-0 flex items-center justify-between px-4 py-3 border-b border-white/[0.08] bg-[#12151d]">
          <h3 className="text-sm font-semibold text-[#f5efe0]">结算战报图</h3>
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={handleDownload}
              className="px-3.5 py-1.5 rounded-lg btn-gold text-xs font-semibold flex items-center gap-1.5 cursor-pointer"
            >
              <Download className="w-3.5 h-3.5" aria-hidden="true" /> 保存图片
            </button>
            <button
              type="button"
              aria-label="关闭战报卡预览"
              onClick={onClose}
              className="p-1.5 rounded-lg hover:bg-white/[0.08] text-zinc-400 hover:text-zinc-100 cursor-pointer"
            >
              <X className="w-5 h-5" aria-hidden="true" />
            </button>
          </div>
        </div>
        <div className="flex-1 min-h-0 p-4 overflow-auto overscroll-contain flex flex-col items-center gap-2.5 bg-[#0a0c10]">
          {imageUrl ? (
            <>
              <img
                src={imageUrl}
                alt="结算战报卡片图"
                className="max-w-full h-auto rounded-xl border border-white/[0.08]"
              />
              <p className="text-[11px] text-zinc-400">手机端可直接长按图片保存或转发给好友</p>
            </>
          ) : (
            <div className="py-12 text-xs text-zinc-400">正在渲染高清战报图…</div>
          )}
        </div>
      </div>
    </div>
  );
};
