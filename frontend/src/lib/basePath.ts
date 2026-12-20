let cachedBasePath: string | null = null;

export function getBasePath(): string {
  if (cachedBasePath !== null) {
    return cachedBasePath;
  }
  const meta = document.querySelector<HTMLMetaElement>('meta[name="app-base-path"]');
  const raw = meta?.content?.trim() ?? "";
  if (!raw || raw === "__BASE_PATH__" || raw === "/") {
    cachedBasePath = "";
  } else {
    cachedBasePath = "/" + raw.replace(/^\/+|\/+$/g, "");
  }
  return cachedBasePath;
}

export function appUrl(path: string): string {
  const base = getBasePath();
  const clean = path.startsWith("/") ? path : `/${path}`;
  return `${base}${clean}`;
}

export function getRelativeRoute(): string {
  const base = getBasePath();
  let p = window.location.pathname;
  if (base && p.startsWith(base)) {
    p = p.slice(base.length) || "/";
  }
  return p.replace(/\/+$/, "") || "/";
}
