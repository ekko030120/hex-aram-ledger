/**
 * Cross-browser clipboard copy helper that works on HTTPS desktop/mobile browsers
 * AND falls back gracefully on WeChat/QQ in-app browsers, older iOS Safari, and HTTP LAN.
 */
export async function copyTextToClipboard(text: string): Promise<boolean> {
  if (!text) return false;

  if (
    typeof navigator !== 'undefined' &&
    navigator.clipboard &&
    typeof navigator.clipboard.writeText === 'function'
  ) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      // Fall through to legacy textarea selection copy
    }
  }

  if (typeof document === 'undefined' || !document.body) {
    return false;
  }

  let ta: HTMLTextAreaElement | null = null;
  try {
    ta = document.createElement('textarea');
    ta.value = text;
    ta.setAttribute('readonly', '');
    ta.setAttribute('aria-hidden', 'true');
    ta.style.position = 'fixed';
    ta.style.top = '0';
    ta.style.left = '0';
    ta.style.width = '1px';
    ta.style.height = '1px';
    ta.style.padding = '0';
    ta.style.border = '0';
    ta.style.opacity = '0';
    ta.style.pointerEvents = 'none';
    ta.style.fontSize = '16px';
    document.body.appendChild(ta);

    try {
      ta.focus({ preventScroll: true });
    } catch {
      ta.focus();
    }
    ta.select();
    ta.setSelectionRange(0, text.length);

    let ok = document.execCommand('copy');
    if (!ok && typeof window !== 'undefined' && typeof window.getSelection === 'function') {
      // Older iOS Safari / WeChat WebView fallback using Range selection
      ta.removeAttribute('readonly');
      ta.contentEditable = 'true';
      const range = document.createRange();
      range.selectNodeContents(ta);
      const selection = window.getSelection();
      if (selection) {
        selection.removeAllRanges();
        selection.addRange(range);
      }
      ta.setSelectionRange(0, text.length);
      ok = document.execCommand('copy');
      selection?.removeAllRanges();
    }
    return ok;
  } catch {
    return false;
  } finally {
    ta?.remove();
  }
}
