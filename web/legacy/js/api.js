/**
 * API Client — 与后端 REST API 通信的唯一入口
 * 严格遵循项目已定义的 envelope 格式: { code, message, data }
 */
const API = (() => {
  const BASE = '/api/v1';
  let token = localStorage.getItem('mcp_token') || '';

  function setToken(t) {
    token = t;
    if (t) localStorage.setItem('mcp_token', t);
    else localStorage.removeItem('mcp_token');
  }

  function getToken() { return token; }

  async function request(method, path, body) {
    const opts = {
      method,
      headers: { 'Content-Type': 'application/json' },
    };
    if (token) opts.headers['Authorization'] = 'Bearer ' + token;
    if (body) opts.body = JSON.stringify(body);

    let res;
    try {
      res = await fetch(BASE + path, opts);
    } catch (e) {
      throw { code: 0, message: '网络请求失败: ' + e.message, data: null };
    }

    let json;
    try { json = await res.json(); }
    catch { json = { code: res.status, message: res.statusText, data: null }; }

    if (json.code !== 0) {
      if (json.code === 401) { setToken(''); window.location.reload(); }
      throw json;
    }
    return json.data;
  }

  return {
    setToken, getToken,
    login: (u, p) => request('POST', '/auth/login', { username: u, password: p }),
    get:  (p)    => request('GET',    p),
    post: (p, b) => request('POST',   p, b),
    put:  (p, b) => request('PUT',    p, b),
    del:  (p)    => request('DELETE',  p),
  };
})();
