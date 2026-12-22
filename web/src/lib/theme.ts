export type Theme = "dark" | "light" | "system";

const system = matchMedia("(prefers-color-scheme: dark)");

export function savedTheme(): Theme {
	const saved = localStorage.getItem("theme");
	return saved === "dark" || saved === "light" ? saved : "system";
}

export function applyTheme(theme: Theme) {
	const dark = theme === "system" ? system.matches : theme === "dark";
	document.documentElement.dataset.theme = dark ? "dark" : "light";
}

export function saveTheme(theme: Theme) {
	localStorage.setItem("theme", theme);
	applyTheme(theme);
}

system.addEventListener("change", () => applyTheme(savedTheme()));
