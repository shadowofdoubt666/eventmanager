import { appUrl } from "./basePath";

export interface PushEnvironment {
  supported: boolean;
  isIOS: boolean;
  isStandalone: boolean;
  needsIOSInstall: boolean;
  permission: NotificationPermission | "unsupported";
}

export function detectPushEnvironment(): PushEnvironment {
  const ua = navigator.userAgent || "";
  const isIOS =
    /iPad|iPhone|iPod/.test(ua) ||
    (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1);
  const isStandalone =
    window.matchMedia?.("(display-mode: standalone)").matches ||
    (navigator as Navigator & { standalone?: boolean }).standalone === true;

  const hasSW = "serviceWorker" in navigator;
  const hasPush = "PushManager" in window && "Notification" in window;
  const needsIOSInstall = isIOS && !isStandalone;

  return {
    supported: hasSW && hasPush && !needsIOSInstall,
    isIOS,
    isStandalone,
    needsIOSInstall,
    permission: "Notification" in window ? Notification.permission : "unsupported",
  };
}

export async function registerServiceWorker(): Promise<ServiceWorkerRegistration | null> {
  if (!("serviceWorker" in navigator)) return null;
  try {
    const scope = appUrl("/");
    return await navigator.serviceWorker.register(appUrl("/sw.js"), { scope });
  } catch {
    return null;
  }
}

export async function getActivePushSubscription(): Promise<PushSubscription | null> {
  if (!("serviceWorker" in navigator) || !("PushManager" in window)) return null;
  try {
    const reg = await navigator.serviceWorker.ready;
    return await reg.pushManager.getSubscription();
  } catch {
    return null;
  }
}

export async function subscribeBrowserPush(vapidPublicKey: string): Promise<{
  endpoint: string;
  keys: { p256dh: string; auth: string };
}> {
  const perm = await Notification.requestPermission();
  if (perm !== "granted") {
    throw new Error("Notification permission was denied");
  }
  const reg = await navigator.serviceWorker.ready;
  let sub = await reg.pushManager.getSubscription();
  if (!sub) {
    try {
      sub = await reg.pushManager.subscribe({
        userVisibleOnly: true,
        applicationServerKey: urlBase64ToUint8Array(vapidPublicKey),
      });
    } catch (err) {
      const msg = err instanceof Error ? err.message : "";
      if (msg.toLowerCase().includes("push service error")) {
        const isBrave = "brave" in navigator;
        if (isBrave) {
          throw new Error(
            'In Brave, enable "Use Google services for push messaging" in brave://settings/privacy, then restart Brave.',
          );
        }
        throw new Error(
          "Browser push service unavailable. Check browser push/privacy settings and make sure you are not in incognito mode.",
        );
      }
      throw err;
    }
  }
  const json = sub.toJSON();
  if (!json.endpoint || !json.keys?.p256dh || !json.keys?.auth) {
    throw new Error("Browser returned incomplete push subscription");
  }
  return {
    endpoint: json.endpoint,
    keys: {
      p256dh: json.keys.p256dh,
      auth: json.keys.auth,
    },
  };
}

export async function unsubscribeBrowserPush(): Promise<string | null> {
  const sub = await getActivePushSubscription();
  if (!sub) return null;
  const endpoint = sub.endpoint;
  await sub.unsubscribe();
  return endpoint;
}

function urlBase64ToUint8Array(base64String: string): Uint8Array<ArrayBuffer> {
  const padding = "=".repeat((4 - (base64String.length % 4)) % 4);
  const base64 = (base64String + padding).replace(/-/g, "+").replace(/_/g, "/");
  const rawData = window.atob(base64);
  const buffer = new ArrayBuffer(rawData.length);
  const outputArray = new Uint8Array(buffer);
  for (let i = 0; i < rawData.length; i += 1) {
    outputArray[i] = rawData.charCodeAt(i);
  }
  return outputArray;
}
