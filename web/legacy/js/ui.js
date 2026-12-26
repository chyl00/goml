/**
 * UI Utilities — Toast / Modal / Confirm / Loading
 */
const UI = (() => {

  /* ---- Toast ---- */
  function toast(message, type = 'info', duration = 3000) {
    const container = document.getElementById('toastContainer');
    const el = document.createElement('div');
    el.className = `toast toast-${type}`;
    const icons = { success: '✓', error: '✕', info: 'ℹ', warning: '⚠' };
    el.innerHTML = `<span style="font-weight:700">${icons[type]||''}</span><span>${esc(message)}</span>`;
    container.appendChild(el);
    setTimeout(() => {
      el.style.opacity = '0';
      el.style.transform = 'translateX(100%)';
      el.style.transition = 'all 250ms ease';
      setTimeout(() => el.remove(), 250);
    }, duration);
  }

  /* ---- Modal ---- */
  function modal(title, bodyHTML, footerHTML) {
    const container = document.getElementById('modalContainer');
    const overlay = document.createElement('div');
    overlay.className = 'modal-overlay';
    overlay.innerHTML = `
      <div class="modal">
        <div class="modal-header">
          <span class="modal-title">${esc(title)}</span>
          <button class="modal-close" onclick="this.closest('.modal-overlay').remove()">✕</button>
        </div>
        <div class="modal-body">${bodyHTML}</div>
        ${footerHTML ? `<div class="modal-footer">${footerHTML}</div>` : ''}
      </div>`;
    overlay.addEventListener('click', e => { if (e.target === overlay) overlay.remove(); });
    container.appendChild(overlay);
    return overlay;
  }

  /* ---- Confirm Dialog ---- */
  function confirm(title, message, onConfirm, confirmText = '确认', danger = true) {
    const footer = `
      <button class="btn btn-secondary" onclick="this.closest('.modal-overlay').remove()">取消</button>
      <button class="btn ${danger ? 'btn-danger' : 'btn-primary'}" id="confirmBtn">${esc(confirmText)}</button>`;
    const overlay = modal(title, `<p style="color:var(--text-secondary)">${esc(message)}</p>`, footer);
    overlay.querySelector('#confirmBtn').onclick = () => {
      overlay.remove();
      onConfirm();
    };
    return overlay;
  }

  /* ---- Loading ---- */
  function loading(container, show = true) {
    if (show) {
      container.innerHTML = '<div class="loading"><div class="spinner"></div></div>';
    }
  }

  /* ---- Empty State ---- */
  function empty(container, text = '暂无数据') {
    container.innerHTML = `<div class="empty-state"><div class="empty-state-icon">📭</div><div class="empty-state-text">${esc(text)}</div></div>`;
  }

  /* ---- Escapes HTML ---- */
  function esc(s) {
    if (s == null) return '';
    const d = document.createElement('div');
    d.textContent = String(s);
    return d.innerHTML;
  }

  /* ---- JSON pretty print ---- */
  function prettyJSON(obj) {
    try { return JSON.stringify(obj, null, 2); }
    catch { return String(obj); }
  }

  return { toast, modal, confirm, loading, empty, esc, prettyJSON };
})();
