/**
 * Mini Compute Platform — Main App
 * 路由注册 / 全局事件 / 页面调度
 */
const App = (() => {
  const NAV = [
    { section: '概览', items: [
      { id: 'dashboard', label: '仪表盘', icon: '📊' },
      { id: 'quickstart', label: '快速开始', icon: '🚀' },
    ]},
    { section: '计算任务', items: [
      { id: 'tasks', label: '任务管理', icon: '📋' },
      { id: 'training', label: '训练任务', icon: '🧠' },
      { id: 'pipelines', label: '流水线', icon: '🔄' },
    ]},
    { section: '推理服务', items: [
      { id: 'inference', label: '推理服务', icon: '🤖' },
      { id: 'gateway', label: '推理网关', icon: '🔌' },
      { id: 'playground', label: 'Playground', icon: '🎮' },
    ]},
    { section: '模型管理', items: [
      { id: 'model-versions', label: '模型版本', icon: '📦' },
      { id: 'experiment-data', label: '实验数据', icon: '🔬' },
      { id: 'exports', label: '导出任务', icon: '📤' },
    ]},
    { section: '在线 IDE', items: [
      { id: 'workspaces', label: '工作空间', icon: '💻' },
      { id: 'repos', label: '代码仓库', icon: '📁' },
      { id: 'ide', label: '代码编辑器', icon: '✏️' },
      { id: 'ai-assist', label: 'AI 辅助', icon: '🧠' },
    ]},
    { section: '治理', items: [
      { id: 'projects', label: '项目管理', icon: '🏢' },
      { id: 'api-keys', label: 'API Key', icon: '🔑' },
      { id: 'audit', label: '审计日志', icon: '📜' },
    ]},
  ];

  let currentPage = 'dashboard';
  const RENDERERS = {};
  const ACTIONS = {};

  function page(id, renderer) { RENDERERS[id] = renderer; }
  function action(name, fn) { ACTIONS[name] = fn; }

  async function init() {
    renderSidebar();
    bindGlobalEvents();
    Object.keys(ACTIONS).forEach(k => { ACTIONS[k] = ACTIONS[k]; });
    await checkAuth();
  }

  async function checkAuth() {
    const token = API.getToken();
    if (!token) { showLogin(); return; }
    try {
      await API.get('/workspaces?limit=1');
      document.getElementById('userName').textContent = '已登录';
      document.getElementById('userAvatar').textContent = '✓';
      navigate('dashboard');
    } catch { showLogin(); }
  }

  function showLogin() {
    document.getElementById('pageContent').innerHTML = `
      <div style="max-width:360px;margin:80px auto">
        <div class="card">
          <div class="card-header"><span class="card-title">登录</span></div>
          <div class="card-body">
            <div class="form-group">
              <label class="form-label">用户名 <span class="required">*</span></label>
              <input class="form-input" id="loginUser" placeholder="admin" value="admin">
            </div>
            <div class="form-group">
              <label class="form-label">密码 <span class="required">*</span></label>
              <input class="form-input" id="loginPass" type="password" placeholder="admin" value="admin">
            </div>
            <button class="btn btn-primary btn-lg" id="loginBtn" style="width:100%">登录</button>
          </div>
        </div>
      </div>`;
    document.getElementById('loginBtn').onclick = doLogin;
    document.getElementById('loginPass').onkeydown = e => { if (e.key === 'Enter') doLogin(); };
  }

  async function doLogin() {
    const u = document.getElementById('loginUser').value.trim();
    const p = document.getElementById('loginPass').value;
    if (!u || !p) { UI.toast('请输入用户名和密码', 'warning'); return; }
    try {
      const data = await API.login(u, p);
      API.setToken(data.token);
      document.getElementById('userName').textContent = u;
      document.getElementById('userAvatar').textContent = u.charAt(0).toUpperCase();
      UI.toast('登录成功', 'success');
      navigate('dashboard');
    } catch (e) { UI.toast(e.message || '登录失败', 'error'); }
  }

  function renderSidebar() {
    const nav = document.getElementById('sidebarNav');
    nav.innerHTML = NAV.map(s => `
      <div class="nav-section">${s.section}</div>
      ${s.items.map(i => `
        <div class="nav-item" data-page="${i.id}">
          <span class="nav-item-icon">${i.icon}</span>
          <span class="nav-item-text">${i.label}</span>
        </div>`).join('')}
    `).join('');
    nav.querySelectorAll('.nav-item').forEach(el => {
      el.onclick = () => navigate(el.dataset.page);
    });
  }

  function navigate(page) {
    currentPage = page;
    document.querySelectorAll('.nav-item').forEach(el => {
      el.classList.toggle('active', el.dataset.page === page);
    });
    const labels = {};
    NAV.forEach(s => s.items.forEach(i => labels[i.id] = i.label));
    document.getElementById('pageTitle').textContent = labels[page] || page;
    document.getElementById('sidebar').classList.remove('mobile-open');
    document.getElementById('sidebarOverlay').classList.remove('active');
    renderPage(page);
  }

  function renderPage(page) {
    const c = document.getElementById('pageContent');
    UI.loading(c);
    if (RENDERERS[page]) RENDERERS[page](c);
    else c.innerHTML = `<div class="empty-state"><div class="empty-state-icon">🚧</div><div class="empty-state-text">页面开发中</div></div>`;
  }

  function bindGlobalEvents() {
    document.getElementById('sidebarToggle').onclick = () => {
      document.getElementById('sidebar').classList.toggle('collapsed');
    };
    document.getElementById('mobileMenuBtn').onclick = () => {
      document.getElementById('sidebar').classList.toggle('mobile-open');
      document.getElementById('sidebarOverlay').classList.toggle('active');
    };
    document.getElementById('sidebarOverlay').onclick = () => {
      document.getElementById('sidebar').classList.remove('mobile-open');
      document.getElementById('sidebarOverlay').classList.remove('active');
    };
    document.getElementById('logoutBtn').onclick = () => {
      UI.confirm('退出登录', '确定要退出登录吗？', () => {
        API.setToken('');
        showLogin();
      });
    };
    document.getElementById('refreshBtn').onclick = () => renderPage(currentPage);
  }

  /* ---- Card shell helper ---- */
  function cardShell(title, bodyHTML, extraHeader = '') {
    return `<div class="card">
      <div class="card-header">
        <span class="card-title">${UI.esc(title)}</span>
        ${extraHeader}
      </div>
      ${bodyHTML}
    </div>`;
  }

  /* ---- Expose ---- */
  return { init, navigate, renderPage, page, action, cardShell,
    run: (name, ...args) => { if (ACTIONS[name]) return ACTIONS[name](...args); } };
})();
