package pwa

// Service worker template placeholders (v11 PwaServiceWorkerTemplate). The
// template is held by the backend (not read from the theme package), because
// an online-edited theme package cannot carry a .js file and the SW behaviour
// is bound to the backend routes (/pwa/offline, /admin/, /api/) and the push
// payload contract, not to the theme (v11 deviation category 1).
const (
	versionPlaceholder = "__CACHE_VERSION__"
	pathPlaceholder    = "__MAC_PATH__"
)

// serviceWorkerSource is v11 PwaServiceWorkerTemplate::SOURCE, byte-for-byte
// (3697 bytes, no trailing newline). It is written as concatenated raw string
// literals only because the Chinese comment on line 4 contains four backticks
// (“ ` “), which cannot appear inside a single raw string.
const serviceWorkerSource = `'use strict';

var CACHE_VERSION = '__CACHE_VERSION__';
var CACHE_NAME = 'cms-pwa-' + CACHE_VERSION;
// 安装目录（` + "`" + `/` + "`" + ` 或 ` + "`" + `/a/` + "`" + `），由后端注入（issue #841，同 v10 sw.js 的安装目录占位符）。
var MAC_PATH = '__MAC_PATH__';
var OFFLINE_URL = '__MAC_PATH__pwa/offline';
var ICON_URL = '__MAC_PATH__theme/default/images/pwa/icon-192.png';
var PRECACHE_URLS = [OFFLINE_URL, ICON_URL];
var BYPASS_PATH = /(^|\/)(admin|api|pwa)(\/|$)/;
var BYPASS_MEDIA = /\.(m3u8|mp4|ts|webm|flv|mkv)(\?|$)/i;

// 站内路径加安装目录前缀（已带前缀的原样返回，同后端 InstallDir::prefix()）。
function withMacPath(path) {
  var head = MAC_PATH.slice(0, -1);
  if (MAC_PATH === '/' || path === head || path.indexOf(MAC_PATH) === 0) {
    return path;
  }
  return MAC_PATH + path.slice(1);
}

// 通知点击地址白名单：只允许 http(s) 绝对地址与站内路径（单个 / 开头），拒绝 //host 与 javascript: 等伪协议。
function safeTarget(url) {
  if (typeof url !== 'string' || url === '') {
    return MAC_PATH;
  }
  if (/^https?:\/\//i.test(url)) {
    return url;
  }
  if (url.charAt(0) === '/' && url.charAt(1) !== '/' && url.charAt(1) !== '\\') {
    return withMacPath(url);
  }
  return MAC_PATH;
}

self.addEventListener('install', function (event) {
  event.waitUntil(
    caches.open(CACHE_NAME).then(function (cache) {
      return Promise.all(PRECACHE_URLS.map(function (url) {
        return cache.add(url).catch(function () { /* 逐项容错：任一失败不阻断安装 */ });
      }));
    }).then(function () {
      return self.skipWaiting();
    })
  );
});

self.addEventListener('activate', function (event) {
  event.waitUntil(
    caches.keys().then(function (keys) {
      return Promise.all(keys.filter(function (key) {
        return key.indexOf('cms-pwa-') === 0 && key !== CACHE_NAME;
      }).map(function (key) {
        return caches.delete(key);
      }));
    }).then(function () {
      return self.clients.claim();
    })
  );
});

self.addEventListener('fetch', function (event) {
  var request = event.request;
  if (request.method !== 'GET') {
    return;
  }
  var url = new URL(request.url);
  if (url.origin !== self.location.origin) {
    return;
  }
  if (BYPASS_PATH.test(url.pathname) || BYPASS_MEDIA.test(url.pathname + url.search)) {
    return;
  }
  // 只对页面导航：先走网络，失败回退离线壳页。
  if (request.mode === 'navigate') {
    event.respondWith(
      fetch(request).catch(function () {
        return caches.open(CACHE_NAME).then(function (cache) {
          return cache.match(OFFLINE_URL);
        }).then(function (cached) {
          return cached || new Response('Offline', { status: 503, headers: { 'Content-Type': 'text/plain; charset=utf-8' } });
        });
      })
    );
  }
});

self.addEventListener('push', function (event) {
  var payload = {};
  try {
    payload = event.data ? event.data.json() : {};
  } catch (e) {
    payload = {};
  }
  var data = payload && typeof payload.data === 'object' && payload.data !== null ? payload.data : {};
  var title = payload.title || 'Notification';
  var options = {
    body: payload.body || '',
    icon: payload.icon || ICON_URL,
    data: { url: safeTarget(payload.url || data.url || MAC_PATH) }
  };
  event.waitUntil(self.registration.showNotification(title, options));
});

self.addEventListener('notificationclick', function (event) {
  event.notification.close();
  var target = safeTarget(event.notification.data && event.notification.data.url);
  event.waitUntil(
    self.clients.matchAll({ type: 'window', includeUncontrolled: true }).then(function (list) {
      var absolute = new URL(target, self.location.origin).href;
      for (var i = 0; i < list.length; i++) {
        if (list[i].url === absolute && 'focus' in list[i]) {
          return list[i].focus();
        }
      }
      return self.clients.openWindow(target);
    })
  );
});`
