// Clipboard API is unavailable on plain-HTTP origins (for example a gateway
// opened through a LAN IP). Fall back to the legacy selection-based copy so
// credential and link buttons keep working in that deployment mode.
export async function copyText(text: string): Promise<void> {
  if (window.isSecureContext && navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text);
      return;
    } catch {
      // Permission policies can still reject the async API; try the fallback.
    }
  }

  const textarea = document.createElement("textarea");
  const previousFocus = document.activeElement as HTMLElement | null;
  textarea.value = text;
  textarea.readOnly = true;
  textarea.setAttribute("aria-hidden", "true");
  textarea.style.position = "fixed";
  textarea.style.top = "0";
  textarea.style.left = "-9999px";
  textarea.style.opacity = "0";
  document.body.appendChild(textarea);

  let copied = false;
  try {
    textarea.focus();
    textarea.select();
    textarea.setSelectionRange(0, text.length);
    copied = document.execCommand("copy");
  } finally {
    textarea.remove();
    previousFocus?.focus();
  }

  if (!copied) {
    throw new Error("浏览器未允许自动复制，请手动选择内容后复制");
  }
}
