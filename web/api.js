// Talks to the local Shelf server. Every request carries the per-launch session token,
// which arrives in the URL fragment (never sent over the network by the browser itself).

const TOKEN = (() => {
  const m = location.hash.match(/(?:^#|&)t=([0-9a-f]+)/);
  if (m) {
    sessionStorage.setItem('shelf-token', m[1]);
    return m[1];
  }
  return sessionStorage.getItem('shelf-token') || '';
})();

export async function api(method, path, body) {
  const headers = { 'X-Shelf-Token': TOKEN };
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  const res = await fetch(path, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (!res.ok) {
    const msg = (await res.text()).trim();
    throw new Error(msg || `${res.status} ${res.statusText}`);
  }
  return res.status === 204 ? null : res.json();
}

// Heartbeat lets the server shut down when the page is gone (tab-mode fallback).
export function startHeartbeat(everyMs = 5000) {
  const beat = () => api('POST', '/api/heartbeat').catch(() => {});
  beat();
  setInterval(beat, everyMs);
}
