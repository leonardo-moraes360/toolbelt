import { initCopyButtons, initThemeToggle } from "./common";

initThemeToggle();
initCopyButtons(".copy-btn", ".code-card");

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
