// UpstreamFetch is the part of fetch the BFF uses to reach the API.
export type UpstreamFetch = (url: URL, init: RequestInit) => Promise<Response>;

// apiBase is where the API is mounted on its Service.
export const apiBase = "/api/v1";

// sessionPath is the API's sign-in and sign-out operations. They are the
// BFF's own: a browser never reaches them through the proxy.
export const sessionPath = `${apiBase}/session`;
