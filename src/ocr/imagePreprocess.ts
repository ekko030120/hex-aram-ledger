export interface ImagePreprocessOptions {
  /** Crop top ratio 0..0.9 */
  cropTop?: number;
  /** Crop bottom ratio 0..0.9 */
  cropBottom?: number;
  /** Crop left ratio 0..0.9 */
  cropLeft?: number;
  /** Crop right ratio 0..0.9 */
  cropRight?: number;
  /** Auto-invert dark LoL UI screenshots to black-text-on-white */
  autoInvertDark?: boolean;
  /** Upscale factor for sharper small scoreboard digits */
  upscale?: number;
  /** Optional hard threshold binarization */
  binarize?: boolean;
}

export interface PreprocessPixelsResult {
  meanLuminance: number;
  inverted: boolean;
}

/**
 * Pure RGBA pixel enhancer for LoL dark-mode scoreboard screenshots.
 * Converts to high-contrast grayscale, auto-inverts dark backgrounds, and stretches contrast.
 */
export function enhanceScoreboardPixels(
  data: Uint8ClampedArray,
  options?: Pick<ImagePreprocessOptions, 'autoInvertDark' | 'binarize'>
): PreprocessPixelsResult {
  const pixelCount = Math.floor(data.length / 4);
  if (pixelCount === 0) {
    return { meanLuminance: 0, inverted: false };
  }

  let lumaSum = 0;
  let minLuma = 255;
  let maxLuma = 0;
  const lumas = new Float32Array(pixelCount);

  for (let i = 0; i < pixelCount; i++) {
    const idx = i * 4;
    const luma = 0.299 * data[idx] + 0.587 * data[idx + 1] + 0.114 * data[idx + 2];
    lumas[i] = luma;
    lumaSum += luma;
    if (luma < minLuma) minLuma = luma;
    if (luma > maxLuma) maxLuma = luma;
  }

  const meanLuminance = lumaSum / pixelCount;
  const shouldInvert = (options?.autoInvertDark ?? true) && meanLuminance < 128;
  const span = Math.max(1, maxLuma - minLuma);

  for (let i = 0; i < pixelCount; i++) {
    let v = ((lumas[i] - minLuma) / span) * 255;
    if (shouldInvert) {
      v = 255 - v;
    }
    // Slight S-curve / contrast boost around midpoint 128
    v = Math.max(0, Math.min(255, (v - 128) * 1.28 + 128));
    if (options?.binarize) {
      v = v >= 165 ? 255 : 0;
    }
    const byte = Math.round(v);
    const idx = i * 4;
    data[idx] = byte;
    data[idx + 1] = byte;
    data[idx + 2] = byte;
    data[idx + 3] = 255;
  }

  return { meanLuminance, inverted: shouldInvert };
}

export async function preprocessScoreboardImage(
  source: Blob | File,
  options?: ImagePreprocessOptions
): Promise<{
  dataUrl: string;
  width: number;
  height: number;
  inverted: boolean;
}> {
  const objectUrl = URL.createObjectURL(source);
  try {
    const img = await new Promise<HTMLImageElement>((resolve, reject) => {
      const el = new Image();
      el.onload = () => resolve(el);
      el.onerror = () => reject(new Error('无法解码图片文件，请上传 PNG/JPG/WebP 截图。'));
      el.src = objectUrl;
    });

    const cropTop = Math.max(0, Math.min(0.85, options?.cropTop ?? 0));
    const cropBottom = Math.max(0, Math.min(0.85, options?.cropBottom ?? 0));
    const cropLeft = Math.max(0, Math.min(0.85, options?.cropLeft ?? 0));
    const cropRight = Math.max(0, Math.min(0.85, options?.cropRight ?? 0));

    const sx = Math.floor(img.naturalWidth * cropLeft);
    const sy = Math.floor(img.naturalHeight * cropTop);
    const sw = Math.max(16, Math.floor(img.naturalWidth * (1 - cropLeft - cropRight)));
    const sh = Math.max(16, Math.floor(img.naturalHeight * (1 - cropTop - cropBottom)));

    const requestedScale = options?.upscale ?? 2;
    const maxDim = 2600;
    const scale = Math.min(requestedScale, maxDim / Math.max(sw, sh, 1));
    const outW = Math.max(16, Math.round(sw * Math.max(1, scale)));
    const outH = Math.max(16, Math.round(sh * Math.max(1, scale)));

    const canvas = document.createElement('canvas');
    canvas.width = outW;
    canvas.height = outH;
    const ctx = canvas.getContext('2d');
    if (!ctx) {
      throw new Error('当前浏览器不支持 Canvas 2D 图像预处理。');
    }
    ctx.imageSmoothingEnabled = true;
    ctx.imageSmoothingQuality = 'high';
    ctx.drawImage(img, sx, sy, sw, sh, 0, 0, outW, outH);

    const imageData = ctx.getImageData(0, 0, outW, outH);
    const { inverted } = enhanceScoreboardPixels(imageData.data, options);
    ctx.putImageData(imageData, 0, 0);

    return {
      dataUrl: canvas.toDataURL('image/png'),
      width: outW,
      height: outH,
      inverted,
    };
  } finally {
    URL.revokeObjectURL(objectUrl);
  }
}
