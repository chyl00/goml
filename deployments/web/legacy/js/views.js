/**
 * Page Renderers — 核心业务页面（仪表盘/任务/训练/推理）
 * 通过 App.page(id, renderer) 注册，onclick 通过 App.run(name, ...) 调用
 */
(() => {
  const { page, action, cardShell } = App;

  /* ---- Dashboard ---- */
  page('dashboard', async (c) => {
    try {
      const [tasks, training] = await Promise.all([
        API.get('/tasks?limit=5'), API.get('/training-jobs?limit=5')]);
      const t = tasks || [], tr = training || [];
      c.innerHTML = `
        <div class="grid-4" style="margin-bottom:24px">
          <div class="stat-card"><div class="stat-label">总任务</div><div class="stat-value">${t.length}</div></div>
          <div class="stat-card"><div class="stat-label">训练任务</div><div class="stat-value">${tr.length}</div></div>
          <div class="stat-card"><div class="stat-label">运行中</div><div class="stat-value" style="color:var(--color-primary)">${t.filter(x=>x.phase==='Running').length}</div></div>
          <div class="stat-card"><div class="stat-label">成功</div><div class="stat-value" style="color:var(--color-success)">${t.filter(x=>x.phase==='Succeeded').length}</div></div>
        </div>
        <div class="grid-2">
          ${cardShell('最近任务', `<div class="table-wrap"><table>
            <thead><tr><th>ID</th><th>状态</th><th>提交人</th></tr></thead>
            <tbody>${t.map(x=>`<tr><td class="mono text-sm">${UI.esc(x.id)}</td><td><span class="badge phase-${x.phase}">${x.phase}</span></td><td>${UI.esc(x.submitter)}</td></tr>`).join('') || '<tr><td colspan="3" class="text-center text-muted">暂无数据</td></tr>'}</tbody></table></div>`)}
          ${cardShell('最近训练', `<div class="table-wrap"><table>
            <thead><tr><th>ID</th><th>状态</th><th>尝试</th></tr></thead>
            <tbody>${tr.map(x=>`<tr><td class="mono text-sm">${UI.esc(x.id)}</td><td><span class="badge phase-${x.phase}">${x.phase}</span></td><td>${x.attempt||0}</td></tr>`).join('') || '<tr><td colspan="3" class="text-center text-muted">暂无数据</td></tr>'}</tbody></table></div>`)}
        </div>`;
    } catch (e) { c.innerHTML = `<div class="empty-state">加载失败: ${UI.esc(e.message)}</div>`; }
  });

  /* ---- Quick Start ---- */
  page('quickstart', async (c) => {
    try {
      const data = await API.get('/quickstart');
      const steps = (data && data.steps) || [];
      c.innerHTML = cardShell('🚀 快速开始 — 3 步跑通第一个任务', `
        <div class="card-body">
          ${steps.map((s, i) => `
            <div style="display:flex;gap:16px;margin-bottom:20px;align-items:flex-start">
              <div style="width:32px;height:32px;border-radius:50%;background:var(--color-primary);color:#fff;display:flex;align-items:center;justify-content:center;font-weight:700;flex-shrink:0">${i+1}</div>
              <div style="flex:1">
                <div style="font-weight:600;margin-bottom:4px">${UI.esc(s.title)}</div>
                <div style="color:var(--text-secondary);font-size:var(--fs-sm);margin-bottom:8px">${UI.esc(s.message)}</div>
                <pre class="code-editor" style="min-height:auto;padding:12px">${UI.esc(UI.prettyJSON(s.exampleSpec))}</pre>
              </div>
            </div>`).join('')}
        </div>`);
    } catch (e) { c.innerHTML = `<div class="empty-state">加载失败: ${UI.esc(e.message)}</div>`; }
  });

  /* ---- Tasks ---- */
  page('tasks', async (c) => {
    try {
      const tasks = await API.get('/tasks?limit=50') || [];
      c.innerHTML = cardShell('任务管理', `<div class="table-wrap"><table>
        <thead><tr><th>ID</th><th>状态</th><th>提交人</th><th>镜像</th><th>创建时间</th><th>操作</th></tr></thead>
        <tbody>${tasks.map(t => `<tr>
          <td class="mono text-sm">${UI.esc(t.id)}</td>
          <td><span class="badge phase-${t.phase}">${t.phase}</span></td>
          <td>${UI.esc(t.submitter)}</td>
          <td class="text-sm text-muted">${UI.esc(t.image||'-')}</td>
          <td class="text-sm text-muted">${t.createdAt ? new Date(t.createdAt).toLocaleString() : '-'}</td>
          <td>
            <button class="btn btn-ghost btn-sm" onclick="App.run('showTaskLogs','${UI.esc(t.id)}')">日志</button>
            ${['Running','Pending','Queued'].includes(t.phase) ? `<button class="btn btn-ghost btn-sm" onclick="App.run('cancelTask','${UI.esc(t.id)}')">取消</button>` : ''}
          </td>
        </tr>`).join('') || '<tr><td colspan="6" class="text-center text-muted">暂无任务</td></tr>'}</tbody></table></div>`,
        `<button class="btn btn-primary btn-sm" onclick="App.run('showTaskForm')">+ 提交任务</button>`);
    } catch (e) { c.innerHTML = `<div class="empty-state">加载失败: ${UI.esc(e.message)}</div>`; }
  });

  action('showTaskForm', () => {
    const body = `
      <div class="form-group"><label class="form-label">任务 ID <span class="required">*</span></label><input class="form-input" id="fTaskId" placeholder="task-001"></div>
      <div class="form-row">
        <div class="form-group"><label class="form-label">镜像 <span class="required">*</span></label><input class="form-input" id="fImage" placeholder="busybox"></div>
        <div class="form-group"><label class="form-label">超时(秒)</label><input class="form-input" id="fTimeout" type="number" value="600"></div>
      </div>
      <div class="form-group"><label class="form-label">命令 (每行一个)</label><textarea class="form-textarea" id="fCommand">echo hello</textarea></div>
      <div class="form-row">
        <div class="form-group"><label class="form-label">提交人</label><input class="form-input" id="fSubmitter" placeholder="alice"></div>
        <div class="form-group"><label class="form-label">并发分组</label><input class="form-input" id="fGroup" placeholder="cpu"></div>
      </div>`;
    const footer = `<button class="btn btn-secondary" onclick="this.closest('.modal-overlay').remove()">取消</button>
      <button class="btn btn-primary" id="submitTaskBtn">提交</button>`;
    const ov = UI.modal('提交任务', body, footer);
    ov.querySelector('#submitTaskBtn').onclick = async () => {
      const cmd = document.getElementById('fCommand').value.split('\n').filter(x=>x.trim()).map(x=>x.trim());
      const payload = {
        id: document.getElementById('fTaskId').value.trim(),
        image: document.getElementById('fImage').value.trim(),
        command: cmd,
        submitter: document.getElementById('fSubmitter').value.trim() || 'anonymous',
        timeoutSeconds: parseInt(document.getElementById('fTimeout').value) || 600,
        concurrencyGroup: document.getElementById('fGroup').value.trim(),
      };
      if (!payload.id || !payload.image) { UI.toast('ID 和镜像必填', 'warning'); return; }
      try {
        await API.post('/tasks', payload);
        UI.toast('任务提交成功', 'success');
        ov.remove(); App.renderPage('tasks');
      } catch (e) { UI.toast(e.message, 'error'); }
    };
  });

  action('showTaskLogs', async (id) => {
    try {
      const res = await fetch('/api/v1/tasks/' + id + '/logs', {
        headers: { 'Authorization': 'Bearer ' + API.getToken() }
      });
      const reader = res.body.getReader();
      const dec = new TextDecoder();
      let log = '';
      while (true) {
        const { done, value } = await reader.read();
        if (done) break;
        log += dec.decode(value, { stream: true });
      }
      UI.modal('任务日志: ' + id, `<pre class="code-editor" style="min-height:400px">${UI.esc(log)}</pre>`);
    } catch (e) { UI.toast('获取日志失败: ' + e.message, 'error'); }
  });

  action('cancelTask', async (id) => {
    UI.confirm('取消任务', `确定取消任务 ${id}?`, async () => {
      try {
        await API.post('/tasks/' + id + '/cancel');
        UI.toast('任务已取消', 'success');
        App.renderPage('tasks');
      } catch (e) { UI.toast(e.message, 'error'); }
    });
  });

  /* ---- Training ---- */
  page('training', async (c) => {
    try {
      const jobs = await API.get('/training-jobs?limit=50') || [];
      c.innerHTML = cardShell('训练任务', `<div class="table-wrap"><table>
        <thead><tr><th>ID</th><th>状态</th><th>Workers</th><th>尝试</th><th>Checkpoint</th><th>操作</th></tr></thead>
        <tbody>${jobs.map(j => `<tr>
          <td class="mono text-sm">${UI.esc(j.id)}</td>
          <td><span class="badge phase-${j.phase}">${j.phase}</span></td>
          <td>${j.workers||1}</td>
          <td>${j.attempt||0}</td>
          <td class="text-sm text-muted">${UI.esc(j.checkpointS3Uri||'-')}</td>
          <td>${(j.phase==='Failed'||j.phase==='TimedOut') ? `<button class="btn btn-ghost btn-sm" onclick="App.run('retryTraining','${UI.esc(j.id)}')">重试</button>` : ''}</td>
        </tr>`).join('') || '<tr><td colspan="6" class="text-center text-muted">暂无训练任务</td></tr>'}</tbody></table></div>`,
        `<button class="btn btn-primary btn-sm" onclick="App.run('showTrainingForm')">+ 提交训练</button>`);
    } catch (e) { c.innerHTML = `<div class="empty-state">加载失败</div>`; }
  });

  action('showTrainingForm', () => {
    const body = `
      <div class="form-group"><label class="form-label">任务 ID <span class="required">*</span></label><input class="form-input" id="fTrainId" placeholder="train-001"></div>
      <div class="form-row">
        <div class="form-group"><label class="form-label">镜像</label><input class="form-input" id="fTrainImage" placeholder="mini-ml-trainer:latest"></div>
        <div class="form-group"><label class="form-label">Workers</label><input class="form-input" id="fTrainWorkers" type="number" value="1" min="1"></div>
      </div>
      <div class="form-row">
        <div class="form-group"><label class="form-label">实验名</label><input class="form-input" id="fTrainExp" placeholder="ml-platform"></div>
        <div class="form-group"><label class="form-label">模型名</label><input class="form-input" id="fTrainModel" placeholder="synthetic-digits-clf"></div>
      </div>
      <div class="form-group"><label class="form-label">训练配置 (YAML)</label><textarea class="form-textarea" id="fTrainConfig">epochs: 2
lr: 0.01
hidden: 64</textarea></div>`;
    const footer = `<button class="btn btn-secondary" onclick="this.closest('.modal-overlay').remove()">取消</button>
      <button class="btn btn-primary" id="submitTrainBtn">提交</button>`;
    const ov = UI.modal('提交训练任务', body, footer);
    ov.querySelector('#submitTrainBtn').onclick = async () => {
      const payload = {
        id: document.getElementById('fTrainId').value.trim(),
        image: document.getElementById('fTrainImage').value.trim(),
        workers: parseInt(document.getElementById('fTrainWorkers').value) || 1,
        experimentName: document.getElementById('fTrainExp').value.trim(),
        modelName: document.getElementById('fTrainModel').value.trim(),
        config: document.getElementById('fTrainConfig').value,
      };
      if (!payload.id) { UI.toast('ID 必填', 'warning'); return; }
      try {
        await API.post('/training-jobs', payload);
        UI.toast('训练任务提交成功', 'success');
        ov.remove(); App.renderPage('training');
      } catch (e) { UI.toast(e.message, 'error'); }
    };
  });

  action('retryTraining', async (id) => {
    try {
      await API.post('/training-jobs/' + id + '/retry');
      UI.toast('重试已触发', 'success');
      App.renderPage('training');
    } catch (e) { UI.toast(e.message, 'error'); }
  });

  /* ---- Pipelines ---- */
  page('pipelines', async (c) => {
    try {
      const p = await API.get('/pipelines?limit=20') || [];
      c.innerHTML = cardShell('训练流水线', `<div class="table-wrap"><table>
        <thead><tr><th>ID</th><th>模型</th><th>状态</th><th>操作</th></tr></thead>
        <tbody>${p.map(x=>`<tr><td class="mono text-sm">${UI.esc(x.id)}</td><td>${UI.esc(x.modelName)}</td>
          <td><span class="badge phase-${x.phase}">${x.phase}</span></td>
          <td>${x.phase==='Failed'?`<button class="btn btn-ghost btn-sm" onclick="App.run('retryPipeline','${UI.esc(x.id)}')">重试</button>`:''}</td></tr>`).join('')||'<tr><td colspan="4" class="text-center text-muted">暂无流水线</td></tr>'}</tbody></table></div>`);
    } catch (e) { c.innerHTML = `<div class="empty-state">加载失败</div>`; }
  });

  action('retryPipeline', async (id) => {
    try { await API.post('/pipelines/' + id + '/retry'); UI.toast('重试已触发','success'); App.renderPage('pipelines'); }
    catch (e) { UI.toast(e.message,'error'); }
  });

  /* ---- Inference Services ---- */
  page('inference', async (c) => {
    try {
      const svcs = await API.get('/inference-services?limit=50') || [];
      c.innerHTML = cardShell('推理服务', `<div class="table-wrap"><table>
        <thead><tr><th>ID</th><th>模型</th><th>副本</th><th>状态</th><th>操作</th></tr></thead>
        <tbody>${svcs.map(s=>`<tr>
          <td class="mono text-sm">${UI.esc(s.id)}</td>
          <td>${UI.esc(s.modelName)}</td>
          <td>${s.replicas||1}</td>
          <td><span class="badge phase-${s.phase||'Pending'}">${s.phase||'Pending'}</span></td>
          <td>
            <button class="btn btn-ghost btn-sm" onclick="App.run('releaseInference','${UI.esc(s.id)}')">发布</button>
            <button class="btn btn-ghost btn-sm" onclick="App.run('rollbackInference','${UI.esc(s.id)}')">回滚</button>
          </td></tr>`).join('')||'<tr><td colspan="5" class="text-center text-muted">暂无服务</td></tr>'}</tbody></table></div>`,
        `<button class="btn btn-primary btn-sm" onclick="App.run('showInferenceForm')">+ 创建服务</button>`);
    } catch (e) { c.innerHTML = `<div class="empty-state">加载失败</div>`; }
  });

  action('showInferenceForm', () => {
    const body = `
      <div class="form-group"><label class="form-label">服务 ID <span class="required">*</span></label><input class="form-input" id="fSvcId" placeholder="svc-001"></div>
      <div class="form-group"><label class="form-label">模型名 <span class="required">*</span></label><input class="form-input" id="fSvcModel" placeholder="qwen-plus"></div>
      <div class="form-row">
        <div class="form-group"><label class="form-label">副本数</label><input class="form-input" id="fSvcReplicas" type="number" value="1" min="1"></div>
        <div class="form-group"><label class="form-label">后端</label><select class="form-select" id="fSvcBackend"><option value="k8s">k8s</option><option value="external">external</option></select></div>
      </div>`;
    const footer = `<button class="btn btn-secondary" onclick="this.closest('.modal-overlay').remove()">取消</button>
      <button class="btn btn-primary" id="submitSvcBtn">创建</button>`;
    const ov = UI.modal('创建推理服务', body, footer);
    ov.querySelector('#submitSvcBtn').onclick = async () => {
      const payload = {
        id: document.getElementById('fSvcId').value.trim(),
        modelName: document.getElementById('fSvcModel').value.trim(),
        replicas: parseInt(document.getElementById('fSvcReplicas').value) || 1,
        backend: document.getElementById('fSvcBackend').value,
      };
      if (!payload.id || !payload.modelName) { UI.toast('ID 和模型名必填','warning'); return; }
      try { await API.post('/inference-services', payload); UI.toast('服务创建成功','success'); ov.remove(); App.renderPage('inference'); }
      catch (e) { UI.toast(e.message,'error'); }
    };
  });

  action('releaseInference', async (id) => {
    try { await API.post('/inference-services/' + id + '/release'); UI.toast('发布成功','success'); App.renderPage('inference'); }
    catch (e) { UI.toast(e.message,'error'); }
  });

  action('rollbackInference', async (id) => {
    try { await API.post('/inference-services/' + id + '/rollback'); UI.toast('回滚成功','success'); App.renderPage('inference'); }
    catch (e) { UI.toast(e.message,'error'); }
  });

  /* ---- Gateway Usage ---- */
  page('gateway', async (c) => {
    try {
      const [usage, stats] = await Promise.all([API.get('/inference/usage?limit=20'), API.get('/inference/stats')]);
      const rows = (usage || []).map(u => `<tr>
        <td class="mono text-sm">${UI.esc(u.id||'-')}</td>
        <td>${UI.esc(u.model||'-')}</td>
        <td>${UI.esc(u.provider||'-')}</td>
        <td class="text-sm">${u.promptTokens||0}</td>
        <td class="text-sm">${u.completionTokens||0}</td>
        <td class="text-sm">${(u.estimatedCost||0).toFixed(4)}</td>
      </tr>`).join('') || '<tr><td colspan="6" class="text-center text-muted">暂无用量</td></tr>';
      c.innerHTML = `
        <div class="grid-4" style="margin-bottom:24px">
          <div class="stat-card"><div class="stat-label">总请求</div><div class="stat-value">${(stats&&stats.totalRequests)||0}</div></div>
          <div class="stat-card"><div class="stat-label">总 Token</div><div class="stat-value">${(stats&&stats.totalTokens)||0}</div></div>
          <div class="stat-card"><div class="stat-label">总成本</div><div class="stat-value">$${(stats&&stats.totalCost||0).toFixed(2)}</div></div>
          <div class="stat-card"><div class="stat-label">服务数</div><div class="stat-value">${(stats&&stats.services)||0}</div></div>
        </div>
        ${cardShell('用量台账', `<div class="table-wrap"><table>
          <thead><tr><th>请求 ID</th><th>模型</th><th>Provider</th><th>Prompt Tokens</th><th>Completion Tokens</th><th>成本</th></tr></thead>
          <tbody>${rows}</tbody></table></div>`)}`;
    } catch (e) { c.innerHTML = `<div class="empty-state">加载失败: ${UI.esc(e.message)}</div>`; }
  });

  /* ---- Playground ---- */
  page('playground', (c) => {
    c.innerHTML = cardShell('🎮 推理 Playground', `
      <div class="card-body">
        <div class="form-row">
          <div class="form-group"><label class="form-label">模型</label><input class="form-input" id="pgModel" value="qwen-plus"></div>
          <div class="form-group"><label class="form-label">Temperature</label><input class="form-input" id="pgTemp" type="number" step="0.1" value="0.7"></div>
        </div>
        <div class="form-group"><label class="form-label">Messages (JSON)</label><textarea class="form-textarea" id="pgMessages">[{"role":"user","content":"hello"}]</textarea></div>
        <button class="btn btn-primary" id="pgRunBtn">运行</button>
        <div id="pgResult" style="margin-top:16px"></div>
      </div>`);
    document.getElementById('pgRunBtn').onclick = async () => {
      let msgs;
      try { msgs = JSON.parse(document.getElementById('pgMessages').value); }
      catch { UI.toast('Messages 不是合法 JSON','error'); return; }
      const body = {
        model: document.getElementById('pgModel').value.trim(),
        messages: msgs,
        temperature: parseFloat(document.getElementById('pgTemp').value) || 0.7,
      };
      UI.loading(document.getElementById('pgResult'));
      try {
        const r = await API.post('/inference/playground', body);
        document.getElementById('pgResult').innerHTML = `
          <div class="ai-panel">
            <div class="ai-panel-header">✨ 模型输出</div>
            <div style="margin-bottom:8px;font-size:var(--fs-sm);color:var(--text-secondary)">
              Provider: ${UI.esc(r.provider)} · 延迟: ${r.latencyMs}ms · Tokens: ${r.promptTokens}+${r.completionTokens}
            </div>
            <div class="ai-suggestion">${UI.esc(r.content)}</div>
          </div>`;
      } catch (e) { document.getElementById('pgResult').innerHTML = `<div class="toast toast-error">${UI.esc(e.message)}</div>`; }
    };
  });
})();
