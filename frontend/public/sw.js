const BASE_PATH = "__BASE_PATH__";
const CACHE_NAME = "eventmanager-shell-__CACHE_VER__";
const APP_ROOT = BASE_PATH ? `${BASE_PATH}/` : "/";

const PRECACHE_URLS = [
  APP_ROOT,
  `${BASE_PATH}/manifest.webmanifest`,
  `${BASE_PATH}/icons/favicon.svg`,
  `${BASE_PATH}/icons/icon-192.png`,
  `${BASE_PATH}/icons/icon-512.png`,
  `${BASE_PATH}/icons/apple-touch-icon.png`,
];

self.addEventListener("install", (event) => {
  event.waitUntil(
    caches
      .open(CACHE_NAME)
      .then((cache) => cache.addAll(PRECACHE_URLS).catch(() => undefined))
      .then(() => self.skipWaiting()),
  );
});

self.addEventListener("activate", (event) => {
  event.waitUntil(
    caches
      .keys()
      .then((keys) =>
        Promise.all(
          keys
            .filter((k) => k.startsWith("eventmanager-shell-") && k !== CACHE_NAME)
            .map((k) => caches.delete(k)),
        ),
      )
      .then(() => self.clients.claim()),
  );
});

self.addEventListener("fetch", (event) => {
  const req = event.request;
  if (req.method !== "GET") return;

  const url = new URL(req.url);

  // Never intercept or HTTP-cache API or auth routes (events are safely cached in IndexedDB).
  const relPath = BASE_PATH && url.pathname.startsWith(BASE_PATH)
    ? url.pathname.slice(BASE_PATH.length)
    : url.pathname;

  if (
    url.origin === self.location.origin &&
    (relPath.startsWith("/api/") || relPath.startsWith("/auth/") || relPath === "/healthz")
  ) {
    return;
  }

  // Cache SF Pro Web fonts from jsDelivr for crisp offline typography on non-Apple devices.
  if (url.origin === "https://cdn.jsdelivr.net" && url.pathname.includes("/sf-font@")) {
    event.respondWith(
      caches.open(CACHE_NAME).then((cache) =>
        cache.match(req).then((hit) => {
          if (hit) return hit;
          return fetch(req).then((res) => {
            if (res.ok) cache.put(req, res.clone());
            return res;
          });
        }),
      ),
    );
    return;
  }

  if (url.origin !== self.location.origin) return;

  // Navigation requests: network-first, fall back to cached app shell when offline.
  if (req.mode === "navigate") {
    event.respondWith(
      fetch(req)
        .then((res) => {
          if (res.ok) {
            const copy = res.clone();
            caches.open(CACHE_NAME).then((cache) => cache.put(APP_ROOT, copy));
          }
          return res;
        })
        .catch(() => caches.match(APP_ROOT)),
    );
    return;
  }

  // Static hashed assets & icons: cache-first.
  if (relPath.startsWith("/assets/") || relPath.startsWith("/icons/")) {
    event.respondWith(
      caches.open(CACHE_NAME).then((cache) =>
        cache.match(req).then((hit) => {
          if (hit) return hit;
          return fetch(req).then((res) => {
            if (res.ok) cache.put(req, res.clone());
            return res;
          });
        }),
      ),
    );
  }
});

self.addEventListener("push", (event) => {
  let data = { title: "EventManager", body: "Upcoming event", tag: "em-reminder", url: APP_ROOT };
  if (event.data) {
    try {
      const parsed = event.data.json();
      data = { ...data, ...parsed };
    } catch {
      data.body = event.data.text() || data.body;
    }
  }

  event.waitUntil(
    self.registration.showNotification(data.title, {
      body: data.body,
      tag: data.tag || "em-reminder",
      icon: `${BASE_PATH}/icons/icon-192.png`,
      badge: `${BASE_PATH}/icons/icon-192.png`,
      renotify: true,
      data: { url: data.url || APP_ROOT },
    }),
  );
});

self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  const targetUrl = (event.notification.data && event.notification.data.url) || APP_ROOT;

  event.waitUntil(
    self.clients.matchAll({ type: "window", includeUncontrolled: true }).then((clients) => {
      for (const client of clients) {
        if ("focus" in client && client.url.includes(APP_ROOT)) {
          return client.focus();
        }
      }
      if (self.clients.openWindow) {
        return self.clients.openWindow(targetUrl);
      }
      return undefined;
    }),
  );
});
