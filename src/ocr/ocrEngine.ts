export type OcrLanguagePreset = 'chi_sim+eng' | 'eng';

export interface OcrProgressUpdate {
  status: string;
  progress: number; // 0..1
}

export interface RunOcrOptions {
  language: OcrLanguagePreset;
  onProgress?: (update: OcrProgressUpdate) => void;
}

const STATUS_CN_MAP: Record<string, string> = {
  'loading tesseract core': '正在加载 OCR WASM 引擎...',
  'initializing tesseract': '正在初始化识别核心...',
  'loading language traineddata': '正在加载中英文字库模型 (首次会缓存到浏览器)...',
  'initializing api': '正在准备识别引擎...',
  'recognizing text': '正在识别结算截图文字与数值...',
};

/**
 * Dynamically imports `tesseract.js` on demand so normal app load stays tiny,
 * runs OCR on the preprocessed scoreboard image, and cleanly terminates the worker.
 */
export async function recognizeScoreboardImage(
  imageSource: string | Blob | File,
  options: RunOcrOptions
): Promise<{ text: string; confidence: number }> {
  const Tesseract = await import('tesseract.js');
  const worker = await Tesseract.createWorker(options.language, 1, {
    logger: (msg) => {
      if (options.onProgress) {
        options.onProgress({
          status: STATUS_CN_MAP[msg.status] || msg.status,
          progress: Number.isFinite(msg.progress) ? msg.progress : 0,
        });
      }
    },
  });

  try {
    await worker.setParameters({
      preserve_interword_spaces: '1',
    });
    const res = await worker.recognize(imageSource);
    return {
      text: res.data.text || '',
      confidence: Number.isFinite(res.data.confidence) ? res.data.confidence : 0,
    };
  } finally {
    await worker.terminate();
  }
}
