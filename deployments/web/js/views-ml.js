/**
 * Page Renderers — 模型管理 / IDE / 治理页面 + 启动
 */
(() => {
  const { page, action, cardShell } = App;

  /* ---- Model Versions ---- */
  page('model-versions', async (c) => {
    try {
      const versions = await API.get('/model-versions?limit=50') || [];
      c.innerHTML = cardShell('模型版本管理', `<div class="table-wrap"><table>
        <thead><tr><th>ID</th><th>模型</th><th>版本</th><th>消融组</th><th>指标</th><th>实验人员</th></tr></thead>
        <tbody>${versions.map(v=>`<tr>
          <td class="mono text-sm">${UI.esc(v.id)}</td>
          <td>${UI.esc(v.modelName)}</td>
          <td><span class="badge badge-primary">${UI.esc(v.version)}</span></td>
          <td>${v.ablationGroup?`<span class="badge badge-info">${UI.esc(v.ablationGroup)}</span>`:'-'}</td>
          <td class="text-sm text-muted">${UI.esc(UI.prettyJSON(v.metrics))}</td>
          <td>${UI.esc(v.experimenter||'-')}</td>
        </tr>`).join('')||'<tr><td colspan="6" class="text-center text-muted">暂无版本</td></tr>'}</tbody></table></div>`,
        `<button class="btn btn-primary btn-sm" onclick="App.run('showModelVersionForm')">+ 注册版本</button>`);
    } catch (e) { c.innerHTML = `<div class="empty-state">加载失败</div>`; }
  });

  action('showModelVersionForm', () => {
    const body = `
      <div class="form-group"><label class="form-label">版本 ID <span class="required">*</span></label><input class="form-input" id="fMvId" placeholder="mv-001"></div>
      <div class="form-row">
        <div class="form-group"><label class="form-label">模型名 <span class="required">*</span></label><input class="form-input" id="fMvName" placeholder="clf"></div>
        <div class="form-group"><label class="form-label">版本 <span class="required">*</span></label><input class="form-input" id="fMvVer" placeholder="v1"></div>
      </div>
      <div class="form-group"><label class="form-label">权重路径</label><input class="form-input" id="fMvWeight" placeholder="s3://checkpoints/v1/model.pt"></div>
      <div class="form-group"><label class="form-label">指标 (JSON)</label><textarea class="form-textarea" id="fMvMetrics">{"accuracy":0.95}</textarea></div>
      <div class="form-group"><label class="form-label">超参数 (JSON)</label><textarea class="form-textarea" id="fMvParams">{"lr":0.001}</textarea></div>
      <div class="form-group"><label class="form-label">消融组</label><input class="form-input" id="fMvAblation" placeholder="ablation-lr"></div>`;
    const footer = `<button class="btn btn-secondary" onclick="this.closest('.modal-overlay').remove()">取消</button>
      <button class="btn btn-primary" id="submitMvBtn">注册</button>`;
    const ov = UI.modal('注册模型版本', body, footer);
    ov.querySelector('#submitMvBtn').onclick = async () => {
      let metrics, params;
      try { metrics = JSON.parse(document.getElementById('fMvMetrics').value); } catch { metrics = {}; }
      try { params = JSON.parse(document.getElementById('fMvParams').value); } catch { params = {}; }
      const payload = {
        id: document.getElementById('fMvId').value.trim(),
        modelName: document.getElementById('fMvName').value.trim(),
        version: document.getElementById('fMvVer').value.trim(),
        weightPath: document.getElementById('fMvWeight').value.trim(),
        metrics, hyperparams: params,
        ablationGroup: document.getElementById('fMvAblation').value.trim(),
      };
      if (!payload.id || !payload.modelName || !payload.version) { UI.toast('ID/模型名/版本必填','warning'); return; }
      try { await API.post('/model-versions', payload); UI.toast('版本注册成功','success'); ov.remove(); App.renderPage('model-versions'); }
      catch (e) { UI.toast(e.message,'error'); }
    };
  });

  /* ---- Experiment Data ---- */
  page('experiment-data', async (c) => {
    try {
      const data = await API.get('/experiment-data?limit=50') || [];
      c.innerHTML = cardShell('实验数据关联', `<div class="table-wrap"><table>
        <thead><tr><th>ID</th><th>数据版本</th><th>来源数据集</th><th>模型版本</th><th>实验人员</th></tr></thead>
        <tbody>${data.map(d=>`<tr>
          <td class="mono text-sm">${UI.esc(d.id)}</td>
          <td>${UI.esc(d.dataVersion)}</td>
          <td class="text-sm text-muted">${UI.esc(d.sourceDataset||'-')}</td>
          <td class="mono text-sm">${UI.esc(d.modelVersionId||'-')}</td>
          <td>${UI.esc(d.experimenter||'-')}</td>
        </tr>`).join('')||'<tr><td colspan="5" class="text-center text-muted">暂无数据</td></tr>'}</tbody></table></div>`,
        `<button class="btn btn-primary btn-sm" onclick="App.run('showExperimentDataForm')">+ 创建记录</button>`);
    } catch (e) { c.innerHTML = `<div class="empty-state">加载失败</div>`; }
  });

  action('showExperimentDataForm', () => {
    const body = `
      <div class="form-group"><label class="form-label">数据 ID <span class="required">*</span></label><input class="form-input" id="fEdId" placeholder="ed-001"></div>
      <div class="form-row">
        <div class="form-group"><label class="form-label">数据版本 <span class="required">*</span></label><input class="form-input" id="fEdVer" placeholder="data-v1"></div>
        <div class="form-group"><label class="form-label">模型版本 ID</label><input class="form-input" id="fEdMv" placeholder="mv-001"></div>
      </div>
      <div class="form-group"><label class="form-label">来源数据集</label><input class="form-input" id="fEdDs" placeholder="s3://datasets/mnist"></div>
      <div class="form-group"><label class="form-label">超参数 (JSON)</label><textarea class="form-textarea" id="fEdParams">{"lr":0.001}</textarea></div>`;
    const footer = `<button class="btn btn-secondary" onclick="this.closest('.modal-overlay').remove()">取消</button>
      <button class="btn btn-primary" id="submitEdBtn">创建</button>`;
    const ov = UI.modal('创建实验数据', body, footer);
    ov.querySelector('#submitEdBtn').onclick = async () => {
      let params;
      try { params = JSON.parse(document.getElementById('fEdParams').value); } catch { params = {}; }
      const payload = {
        id: document.getElementById('fEdId').value.trim(),
        dataVersion: document.getElementById('fEdVer').value.trim(),
        modelVersionId: document.getElementById('fEdMv').value.trim(),
        sourceDataset: document.getElementById('fEdDs').value.trim(),
        hyperparams: params,
      };
      if (!payload.id || !payload.dataVersion) { UI.toast('ID 和数据版本必填','warning'); return; }
      try { await API.post('/experiment-data', payload); UI.toast('创建成功','success'); ov.remove(); App.renderPage('experiment-data'); }
      catch (e) { UI.toast(e.message,'error'); }
    };
  });

  /* ---- Exports ---- */
  page('exports', async (c) => {
    try {
      const jobs = await API.get('/exports?limit=50') || [];
      c.innerHTML = cardShell('导出任务', `<div class="table-wrap"><table>
        <thead><tr><th>ID</th><th>类型</th><th>目标数</th><th>格式</th><th>状态</th><th>结果路径</th></tr></thead>
        <tbody>${jobs.map(j=>`<tr>
          <td class="mono text-sm">${UI.esc(j.id)}</td>
          <td><span class="badge badge-gray">${UI.esc(j.type)}</span></td>
          <td class="text-sm text-muted">${(j.targetIds||[]).length} 项</td>
          <td>${UI.esc(j.format)}</td>
          <td><span class="badge phase-${j.status==='completed'?'Succeeded':j.status==='failed'?'Failed':'Running'}">${UI.esc(j.status)}</span></td>
          <td class="text-sm text-muted">${UI.esc(j.resultPath||'-')}</td>
        </tr>`).join('')||'<tr><td colspan="6" class="text-center text-muted">暂无导出</td></tr>'}</tbody></table></div>`,
        `<button class="btn btn-primary btn-sm" onclick="App.run('showExportForm')">+ 创建导出</button>`);
    } catch (e) { c.innerHTML = `<div class="empty-state">加载失败</div>`; }
  });

  action('showExportForm', () => {
    const body = `
      <div class="form-group"><label class="form-label">导出 ID <span class="required">*</span></label><input class="form-input" id="fExpId" placeholder="export-001"></div>
      <div class="form-row">
        <div class="form-group"><label class="form-label">类型 <span class="required">*</span></label><select class="form-select" id="fExpType"><option value="model_version">模型版本</option><option value="experiment_data">实验数据</option><option value="batch">批量</option></select></div>
        <div class="form-group"><label class="form-label">格式</label><select class="form-select" id="fExpFormat"><option value="zip">zip</option><option value="tar">tar</option></select></div>
      </div>
      <div class="form-group"><label class="form-label">目标 ID (逗号分隔) <span class="required">*</span></label><input class="form-input" id="fExpTargets" placeholder="mv-001,ed-001"></div>`;
    const footer = `<button class="btn btn-secondary" onclick="this.closest('.modal-overlay').remove()">取消</button>
      <button class="btn btn-primary" id="submitExpBtn">创建</button>`;
    const ov = UI.modal('创建导出', body, footer);
    ov.querySelector('#submitExpBtn').onclick = async () => {
      const targets = document.getElementById('fExpTargets').value.split(',').map(s=>s.trim()).filter(Boolean);
      const payload = {
        id: document.getElementById('fExpId').value.trim(),
        type: document.getElementById('fExpType').value,
        targetIds: targets,
        format: document.getElementById('fExpFormat').value,
      };
      if (!payload.id || targets.length===0) { UI.toast('ID 和目标必填','warning'); return; }
      try { await API.post('/exports', payload); UI.toast('导出任务已创建','success'); ov.remove(); App.renderPage('exports'); }
      catch (e) { UI.toast(e.message,'error'); }
    };
  });

  /* ---- Workspaces ---- */
  page('workspaces', async (c) => {
    try {
      const ws = await API.get('/workspaces?limit=50') || [];
      c.innerHTML = cardShell('工作空间', `<div class="table-wrap"><table>
        <thead><tr><th>ID</th><th>名称</th><th>描述</th><th>创建时间</th><th>操作</th></tr></thead>
        <tbody>${ws.map(w=>`<tr>
          <td class="mono text-sm">${UI.esc(w.id)}</td>
          <td>${UI.esc(w.name)}</td>
          <td class="text-sm text-muted">${UI.esc(w.description||'-')}</td>
          <td class="text-sm text-muted">${w.createdAt?new Date(w.createdAt).toLocaleDateString():'-'}</td>
          <td><button class="btn btn-ghost btn-sm" onclick="App.navigate('repos')">仓库</button></td>
        </tr>`).join('')||'<tr><td colspan="5" class="text-center text-muted">暂无工作空间</td></tr>'}</tbody></table></div>`,
        `<button class="btn btn-primary btn-sm" onclick="App.run('showWorkspaceForm')">+ 创建</button>`);
    } catch (e) { c.innerHTML = `<div class="empty-state">加载失败</div>`; }
  });

  action('showWorkspaceForm', () => {
    const body = `
      <div class="form-group"><label class="form-label">ID <span class="required">*</span></label><input class="form-input" id="fWsId" placeholder="ws-001"></div>
      <div class="form-group"><label class="form-label">名称 <span class="required">*</span></label><input class="form-input" id="fWsName" placeholder="my-lab"></div>
      <div class="form-group"><label class="form-label">描述</label><input class="form-input" id="fWsDesc" placeholder="我的实验空间"></div>`;
    const footer = `<button class="btn btn-secondary" onclick="this.closest('.modal-overlay').remove()">取消</button>
      <button class="btn btn-primary" id="submitWsBtn">创建</button>`;
    const ov = UI.modal('创建工作空间', body, footer);
    ov.querySelector('#submitWsBtn').onclick = async () => {
      const payload = {
        id: document.getElementById('fWsId').value.trim(),
        name: document.getElementById('fWsName').value.trim(),
        description: document.getElementById('fWsDesc').value.trim(),
      };
      if (!payload.id || !payload.name) { UI.toast('ID 和名称必填','warning'); return; }
      try { await API.post('/workspaces', payload); UI.toast('创建成功','success'); ov.remove(); App.renderPage('workspaces'); }
      catch (e) { UI.toast(e.message,'error'); }
    };
  });

  /* ---- Repos ---- */
  page('repos', async (c) => {
    try {
      const wsList = await API.get('/workspaces?limit=50') || [];
      if (!wsList.length) { UI.empty(c, '请先创建工作空间'); return; }
      let repos = [];
      for (const ws of wsList) {
        const r = await API.get('/workspaces/' + ws.id + '/repos?limit=50') || [];
        repos = repos.concat(r.map(x => ({...x, workspaceName: ws.name})));
      }
      c.innerHTML = cardShell('代码仓库', `<div class="table-wrap"><table>
        <thead><tr><th>ID</th><th>名称</th><th>语言</th><th>工作空间</th><th>操作</th></tr></thead>
        <tbody>${repos.map(r=>`<tr>
          <td class="mono text-sm">${UI.esc(r.id)}</td>
          <td>${UI.esc(r.name)}</td>
          <td><span class="badge badge-gray">${UI.esc(r.language||'-')}</span></td>
          <td>${UI.esc(r.workspaceName)}</td>
          <td><button class="btn btn-ghost btn-sm" onclick="App.navigate('ide')">打开 IDE</button></td>
        </tr>`).join('')||'<tr><td colspan="5" class="text-center text-muted">暂无仓库</td></tr>'}</tbody></table></div>`,
        `<button class="btn btn-primary btn-sm" onclick="App.run('showRepoForm')">+ 创建仓库</button>`);
    } catch (e) { c.innerHTML = `<div class="empty-state">加载失败</div>`; }
  });

  action('showRepoForm', async () => {
    const wsList = await API.get('/workspaces?limit=50') || [];
    if (!wsList.length) { UI.toast('请先创建工作空间','warning'); return; }
    const wsOptions = wsList.map(w=>`<option value="${UI.esc(w.id)}">${UI.esc(w.name)}</option>`).join('');
    const body = `
      <div class="form-group"><label class="form-label">工作空间 <span class="required">*</span></label><select class="form-select" id="fRepoWs">${wsOptions}</select></div>
      <div class="form-group"><label class="form-label">仓库 ID <span class="required">*</span></label><input class="form-input" id="fRepoId" placeholder="repo-001"></div>
      <div class="form-row">
        <div class="form-group"><label class="form-label">名称 <span class="required">*</span></label><input class="form-input" id="fRepoName" placeholder="train-project"></div>
        <div class="form-group"><label class="form-label">语言</label><input class="form-input" id="fRepoLang" placeholder="python"></div>
      </div>`;
    const footer = `<button class="btn btn-secondary" onclick="this.closest('.modal-overlay').remove()">取消</button>
      <button class="btn btn-primary" id="submitRepoBtn">创建</button>`;
    const ov = UI.modal('创建仓库', body, footer);
    ov.querySelector('#submitRepoBtn').onclick = async () => {
      const payload = {
        id: document.getElementById('fRepoId').value.trim(),
        name: document.getElementById('fRepoName').value.trim(),
        language: document.getElementById('fRepoLang').value.trim(),
      };
      const wsId = document.getElementById('fRepoWs').value;
      if (!payload.id || !payload.name) { UI.toast('ID 和名称必填','warning'); return; }
      try { await API.post('/workspaces/' + wsId + '/repos', payload); UI.toast('仓库创建成功','success'); ov.remove(); App.renderPage('repos'); }
      catch (e) { UI.toast(e.message,'error'); }
    };
  });

  /* ---- IDE Code Editor ---- */
  page('ide', async (c) => {
    try {
      const wsList = await API.get('/workspaces?limit=50') || [];
      if (!wsList.length) { UI.empty(c, '请先创建工作空间'); return; }
      let allRepos = [];
      for (const ws of wsList) {
        const r = await API.get('/workspaces/' + ws.id + '/repos?limit=50') || [];
        allRepos = allRepos.concat(r);
      }
      if (!allRepos.length) { UI.empty(c, '请先创建仓库'); return; }

      c.innerHTML = cardShell('✏️ 代码编辑器', `
        <div class="card-body">
          <div class="form-row">
            <div class="form-group">
              <label class="form-label">仓库</label>
              <select class="form-select" id="ideRepoSelect">
                ${allRepos.map(r=>`<option value="${UI.esc(r.id)}">${UI.esc(r.name)}</option>`).join('')}
              </select>
            </div>
            <div class="form-group">
              <label class="form-label">文件路径</label>
              <input class="form-input" id="ideFilePath" placeholder="train.py" value="train.py">
            </div>
          </div>
          <div class="code-editor">
            <textarea id="ideEditor" placeholder="# 在此编写代码..." spellcheck="false"># 在此编写代码...</textarea>
          </div>
          <div class="flex gap-2" style="margin-top:12px">
            <button class="btn btn-primary btn-sm" id="ideSaveBtn">保存</button>
            <button class="btn btn-secondary btn-sm" id="ideCommitBtn">提交版本</button>
            <button class="btn btn-success btn-sm" id="ideRunBtn">运行实验</button>
          </div>
          <div id="ideCommits" style="margin-top:16px"></div>
        </div>`);

      let currentRepo = allRepos[0].id;
      document.getElementById('ideRepoSelect').onchange = (e) => {
        currentRepo = e.target.value;
        loadFiles();
      };

      async function loadFiles() {
        try {
          const files = await API.get('/repos/' + currentRepo + '/files') || [];
          const commitList = document.getElementById('ideCommits');
          if (!files.length) { commitList.innerHTML = ''; return; }
          const firstFile = files.find(f => !f.isDir) || files[0];
          if (firstFile) {
            document.getElementById('ideFilePath').value = firstFile.path;
            try {
              const f = await API.get('/repos/' + currentRepo + '/files/' + encodeURIComponent(firstFile.path));
              document.getElementById('ideEditor').value = f.content || '';
            } catch {}
          }
          const commits = await API.get('/repos/' + currentRepo + '/commits?limit=10') || [];
          commitList.innerHTML = commits.length ? `
            <div class="card">
              <div class="card-header"><span class="card-title">提交历史</span></div>
              <div class="table-wrap"><table>
                <thead><tr><th>Hash</th><th>说明</th><th>作者</th><th>时间</th></tr></thead>
                <tbody>${commits.map(cm=>`<tr>
                  <td class="mono text-sm">${UI.esc(cm.hash)}</td>
                  <td>${UI.esc(cm.message)}</td>
                  <td>${UI.esc(cm.author)}</td>
                  <td class="text-sm text-muted">${cm.createdAt?new Date(cm.createdAt).toLocaleString():'-'}</td>
                </tr>`).join('')}</tbody></table></div>
            </div>` : '';
        } catch (e) { console.error(e); }
      }

      document.getElementById('ideSaveBtn').onclick = async () => {
        const path = document.getElementById('ideFilePath').value.trim();
        const content = document.getElementById('ideEditor').value;
        if (!path) { UI.toast('文件路径必填','warning'); return; }
        try {
          await API.put('/repos/' + currentRepo + '/files/' + encodeURIComponent(path), { content });
          UI.toast('文件已保存','success');
        } catch (e) { UI.toast(e.message,'error'); }
      };

      document.getElementById('ideCommitBtn').onclick = async () => {
        const path = document.getElementById('ideFilePath').value.trim();
        const message = prompt('提交说明:');
        if (!message) return;
        try {
          await API.post('/repos/' + currentRepo + '/commits', {
            message,
            files: [{ path, action: 'modified' }],
          });
          UI.toast('版本已提交','success');
          loadFiles();
        } catch (e) { UI.toast(e.message,'error'); }
      };

      document.getElementById('ideRunBtn').onclick = async () => {
        const type = confirm('运行类型:\n确定 = 训练\n取消 = 推理') ? 'training' : 'inference';
        const runId = 'run-' + Date.now();
        try {
          await API.post('/repos/' + currentRepo + '/experiment-runs', {
            id: runId, type, params: {}, envConfig: {},
          });
          UI.toast('实验已触发: ' + runId,'success');
        } catch (e) { UI.toast(e.message,'error'); }
      };

      loadFiles();
    } catch (e) { c.innerHTML = `<div class="empty-state">加载失败: ${UI.esc(e.message)}</div>`; }
  });

  /* ---- AI Assist ---- */
  page('ai-assist', (c) => {
    c.innerHTML = cardShell('🤖 AI 辅助编辑', `
      <div class="card-body">
        <div class="form-row">
          <div class="form-group"><label class="form-label">操作类型 <span class="required">*</span></label>
            <select class="form-select" id="aiAction">
              <option value="complete">代码补全</option>
              <option value="fix">错误修复</option>
              <option value="generate">功能生成</option>
              <option value="explain">代码解释</option>
            </select>
          </div>
          <div class="form-group"><label class="form-label">语言</label><input class="form-input" id="aiLang" placeholder="python" value="python"></div>
        </div>
        <div class="form-group"><label class="form-label">提示 (generate 时使用)</label><input class="form-input" id="aiPrompt" placeholder="实现一个简单的 MNIST 分类器"></div>
        <div class="form-group"><label class="form-label">代码 <span class="required">*</span></label><textarea class="form-textarea" id="aiCode" placeholder="在此粘贴代码..." style="min-height:200px"></textarea></div>
        <button class="btn btn-primary" id="aiRunBtn">请求 AI 辅助</button>
        <div id="aiResult" style="margin-top:16px"></div>
      </div>`);
    document.getElementById('aiRunBtn').onclick = async () => {
      const code = document.getElementById('aiCode').value.trim();
      if (!code) { UI.toast('代码必填','warning'); return; }
      const payload = {
        action: document.getElementById('aiAction').value,
        code,
        language: document.getElementById('aiLang').value.trim(),
        prompt: document.getElementById('aiPrompt').value.trim(),
      };
      UI.loading(document.getElementById('aiResult'));
      try {
        const r = await API.post('/ai/assist', payload);
        document.getElementById('aiResult').innerHTML = `
          <div class="ai-panel">
            <div class="ai-panel-header">🤖 AI 建议</div>
            <div style="font-size:var(--fs-sm);color:var(--text-secondary);margin-bottom:8px">${UI.esc(r.explanation)}</div>
            <div class="ai-suggestion">${UI.esc(r.suggestion)}</div>
          </div>`;
      } catch (e) { document.getElementById('aiResult').innerHTML = `<div class="toast toast-error">${UI.esc(e.message)}</div>`; }
    };
  });

  /* ---- Projects ---- */
  page('projects', async (c) => {
    try {
      const projects = await API.get('/projects?limit=50') || [];
      c.innerHTML = cardShell('项目管理', `<div class="table-wrap"><table>
        <thead><tr><th>ID</th><th>名称</th><th>Namespace</th><th>Owner</th><th>GPU 配额</th><th>操作</th></tr></thead>
        <tbody>${projects.map(p=>`<tr>
          <td class="mono text-sm">${UI.esc(p.id)}</td>
          <td>${UI.esc(p.name)}</td>
          <td class="mono text-sm">${UI.esc(p.namespace)}</td>
          <td>${UI.esc(p.owner||'-')}</td>
          <td>${p.gpuRequest||0}</td>
          <td><button class="btn btn-ghost btn-sm" onclick="App.run('deleteProject','${UI.esc(p.id)}')">删除</button></td>
        </tr>`).join('')||'<tr><td colspan="6" class="text-center text-muted">暂无项目</td></tr>'}</tbody></table></div>`,
        `<button class="btn btn-primary btn-sm" onclick="App.run('showProjectForm')">+ 创建项目</button>`);
    } catch (e) { c.innerHTML = `<div class="empty-state">加载失败</div>`; }
  });

  action('showProjectForm', () => {
    const body = `
      <div class="form-group"><label class="form-label">项目 ID <span class="required">*</span></label><input class="form-input" id="fProjId" placeholder="proj-001"></div>
      <div class="form-row">
        <div class="form-group"><label class="form-label">名称 <span class="required">*</span></label><input class="form-input" id="fProjName" placeholder="team-a"></div>
        <div class="form-group"><label class="form-label">Owner</label><input class="form-input" id="fProjOwner" placeholder="alice"></div>
      </div>
      <div class="form-row">
        <div class="form-group"><label class="form-label">CPU 配额</label><input class="form-input" id="fProjCpu" type="number" value="4000"></div>
        <div class="form-group"><label class="form-label">GPU 配额</label><input class="form-input" id="fProjGpu" type="number" value="1"></div>
      </div>`;
    const footer = `<button class="btn btn-secondary" onclick="this.closest('.modal-overlay').remove()">取消</button>
      <button class="btn btn-primary" id="submitProjBtn">创建</button>`;
    const ov = UI.modal('创建项目', body, footer);
    ov.querySelector('#submitProjBtn').onclick = async () => {
      const payload = {
        id: document.getElementById('fProjId').value.trim(),
        name: document.getElementById('fProjName').value.trim(),
        owner: document.getElementById('fProjOwner').value.trim(),
        cpuRequest: parseInt(document.getElementById('fProjCpu').value) || 0,
        gpuRequest: parseInt(document.getElementById('fProjGpu').value) || 0,
      };
      if (!payload.id || !payload.name) { UI.toast('ID 和名称必填','warning'); return; }
      try { await API.post('/projects', payload); UI.toast('项目创建成功','success'); ov.remove(); App.renderPage('projects'); }
      catch (e) { UI.toast(e.message,'error'); }
    };
  });

  action('deleteProject', async (id) => {
    UI.confirm('删除项目', `确定删除项目 ${id}? K8s namespace 将级联删除.`, async () => {
      try { await API.del('/projects/' + id); UI.toast('项目已删除','success'); App.renderPage('projects'); }
      catch (e) { UI.toast(e.message,'error'); }
    });
  });

  /* ---- API Keys ---- */
  page('api-keys', async (c) => {
    try {
      const keys = await API.get('/inference/api-keys?limit=50') || [];
      c.innerHTML = cardShell('API Key 管理', `<div class="table-wrap"><table>
        <thead><tr><th>ID</th><th>名称</th><th>项目</th><th>RPM</th><th>TPM</th><th>操作</th></tr></thead>
        <tbody>${keys.map(k=>`<tr>
          <td class="mono text-sm">${UI.esc(k.id)}</td>
          <td>${UI.esc(k.name)}</td>
          <td>${UI.esc(k.project||'-')}</td>
          <td>${k.rpmLimit||0}</td>
          <td>${k.tpmLimit||0}</td>
          <td><button class="btn btn-ghost btn-sm" onclick="App.run('deleteAPIKey','${UI.esc(k.id)}')">吊销</button></td>
        </tr>`).join('')||'<tr><td colspan="6" class="text-center text-muted">暂无 Key</td></tr>'}</tbody></table></div>`,
        `<button class="btn btn-primary btn-sm" onclick="App.run('showAPIKeyForm')">+ 创建 Key</button>`);
    } catch (e) { c.innerHTML = `<div class="empty-state">加载失败</div>`; }
  });

  action('showAPIKeyForm', () => {
    const body = `
      <div class="form-row">
        <div class="form-group"><label class="form-label">ID <span class="required">*</span></label><input class="form-input" id="fKeyId" placeholder="key-001"></div>
        <div class="form-group"><label class="form-label">名称 <span class="required">*</span></label><input class="form-input" id="fKeyName" placeholder="alice-key"></div>
      </div>
      <div class="form-row">
        <div class="form-group"><label class="form-label">项目</label><input class="form-input" id="fKeyProject" placeholder="team-a"></div>
        <div class="form-group"><label class="form-label">RPM 限制</label><input class="form-input" id="fKeyRpm" type="number" value="60"></div>
      </div>`;
    const footer = `<button class="btn btn-secondary" onclick="this.closest('.modal-overlay').remove()">取消</button>
      <button class="btn btn-primary" id="submitKeyBtn">创建</button>`;
    const ov = UI.modal('创建 API Key', body, footer);
    ov.querySelector('#submitKeyBtn').onclick = async () => {
      const payload = {
        id: document.getElementById('fKeyId').value.trim(),
        name: document.getElementById('fKeyName').value.trim(),
        project: document.getElementById('fKeyProject').value.trim(),
        rpmLimit: parseInt(document.getElementById('fKeyRpm').value) || 0,
      };
      if (!payload.id || !payload.name) { UI.toast('ID 和名称必填','warning'); return; }
      try {
        const r = await API.post('/inference/api-keys', payload);
        UI.modal('API Key 已创建', `<p>明文 Key（仅显示一次）:</p><pre class="code-editor">${UI.esc(r.key)}</pre>`);
        ov.remove();
        App.renderPage('api-keys');
      } catch (e) { UI.toast(e.message,'error'); }
    };
  });

  action('deleteAPIKey', async (id) => {
    UI.confirm('吊销 API Key', `确定吊销 ${id}?`, async () => {
      try { await API.del('/inference/api-keys/' + id); UI.toast('已吊销','success'); App.renderPage('api-keys'); }
      catch (e) { UI.toast(e.message,'error'); }
    });
  });

  /* ---- Audit Log ---- */
  page('audit', async (c) => {
    try {
      const logs = await API.get('/audit?limit=50') || [];
      c.innerHTML = cardShell('审计日志', `<div class="table-wrap"><table>
        <thead><tr><th>时间</th><th>操作</th><th>资源</th><th>操作人</th></tr></thead>
        <tbody>${logs.map(a=>`<tr>
          <td class="text-sm text-muted">${a.createdAt?new Date(a.createdAt).toLocaleString():'-'}</td>
          <td><span class="badge badge-gray">${UI.esc(a.action||'-')}</span></td>
          <td class="mono text-sm">${UI.esc(a.resource||'-')}</td>
          <td>${UI.esc(a.actor||'-')}</td>
        </tr>`).join('')||'<tr><td colspan="4" class="text-center text-muted">暂无日志</td></tr>'}</tbody></table></div>`);
    } catch (e) { c.innerHTML = `<div class="empty-state">加载失败: ${UI.esc(e.message)}</div>`; }
  });

  /* ---- Bootstrap ---- */
  App.init();
})();
