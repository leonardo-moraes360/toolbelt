export function initThemeToggle(): void {
  document.querySelector(".theme-btn")?.addEventListener("click", () => {
    const next = document.documentElement.dataset.theme === "light" ? "dark" : "light";
    document.documentElement.dataset.theme = next;
    try {
      localStorage.setItem("toolbelt-theme", next);
    } catch {}
  });
}

export function initCopyButtons(buttonSelector: string, containerSelector: string): void {
  for (const btn of document.querySelectorAll<HTMLButtonElement>(buttonSelector)) {
    btn.addEventListener("click", async () => {
      const code = btn.closest(containerSelector)?.querySelector("pre")?.textContent ?? "";
      try {
        await navigator.clipboard.writeText(code);
        const label = btn.textContent;
        btn.textContent = btn.dataset.copied ?? label;
        setTimeout(() => (btn.textContent = label), 1500);
      } catch {}
    });
  }
}
