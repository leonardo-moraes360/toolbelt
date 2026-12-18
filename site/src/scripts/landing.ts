document.querySelector(".theme-btn")?.addEventListener("click", () => {
  const next = document.documentElement.dataset.theme === "light" ? "dark" : "light";
  document.documentElement.dataset.theme = next;
  try {
    localStorage.setItem("toolbelt-theme", next);
  } catch {}
});

const menuBtn = document.querySelector<HTMLButtonElement>(".menu-btn");
const mobileNav = document.getElementById("mobile-nav");
menuBtn?.addEventListener("click", () => {
  const open = mobileNav?.classList.toggle("open") ?? false;
  menuBtn.setAttribute("aria-expanded", String(open));
});

mobileNav?.querySelectorAll("a").forEach((a) => {
  a.addEventListener("click", () => {
    mobileNav.classList.remove("open");
    menuBtn?.setAttribute("aria-expanded", "false");
  });
});

for (const btn of document.querySelectorAll<HTMLButtonElement>(".copy-btn")) {
  btn.addEventListener("click", async () => {
    const code = btn.closest(".code-card")?.querySelector("pre")?.textContent ?? "";
    try {
      await navigator.clipboard.writeText(code);
      const label = btn.textContent;
      btn.textContent = btn.dataset.copied ?? label;
      setTimeout(() => (btn.textContent = label), 1500);
    } catch {}
  });
}
