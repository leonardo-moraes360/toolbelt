let onCommandHook = null;

export function setCommandHook(fn) {
  onCommandHook = fn;
}

export async function apiRequest(path, opts = {}) {
  const init = {
    method: opts.method || "GET",
    credentials: "same-origin",
    headers: {
      Accept: "application/json",
    },
  };
  if (opts.body !== undefined) {
    init.headers["Content-Type"] = "application/json";
    init.body = JSON.stringify(opts.body);
  }
  const res = await fetch(path, init);
  const text = await res.text();
  let data = null;
  try {
    data = text ? JSON.parse(text) : null;
  } catch {
    data = { raw: text };
  }
  if (!res.ok) {
    const msg = (data && data.error) ? data.error : `HTTP ${res.status}`;
    throw new Error(msg);
  }
  if (onCommandHook && data && data.command) {
    onCommandHook(data.command);
  }
  return data;
}
