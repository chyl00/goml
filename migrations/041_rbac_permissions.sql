-- 041 RBAC：角色权限目录映射表（角色 → 权限码），支持动态角色与权限分配
-- 幂等：ADD COLUMN IF NOT EXISTS / CREATE TABLE IF NOT EXISTS / ON CONFLICT DO NOTHING

-- 内置角色标记：内置角色不可删除；admin 权限不可修改（始终拥有全部权限）
ALTER TABLE roles ADD COLUMN IF NOT EXISTS builtin BOOLEAN NOT NULL DEFAULT false;
UPDATE roles SET builtin = true WHERE name IN ('admin', 'submit', 'viewer');
UPDATE roles SET builtin = false WHERE name NOT IN ('admin', 'submit', 'viewer');

-- 角色权限映射：权限码必须属于 internal/auth/permissions.go 中的 PermissionCatalog
CREATE TABLE IF NOT EXISTS role_permissions (
    role_name   TEXT NOT NULL REFERENCES roles(name) ON DELETE CASCADE,
    permission  TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (role_name, permission)
);
CREATE INDEX IF NOT EXISTS idx_role_permissions_role ON role_permissions (role_name);

-- 默认权限种子：admin 拥有目录内全部权限（中间件对 admin 仍直接放行，避免被锁死）
INSERT INTO role_permissions (role_name, permission)
SELECT 'admin', p
FROM unnest(ARRAY[
    'dashboard:view', 'dashboard:write', 'quickstart:view',
    'tasks:view', 'tasks:write', 'tasks:admin',
    'training:view', 'training:write',
    'pipelines:view', 'pipelines:write',
    'inference:view', 'inference:write', 'inference:admin',
    'gateway:view', 'gateway:write',
    'playground:view', 'playground:use',
    'models:view', 'models:write', 'models:admin',
    'experiments:view', 'experiments:write',
    'exports:view', 'exports:write',
    'workspaces:view', 'repos:view', 'ide:view', 'ide:write', 'ai:view', 'ai:use',
    'projects:view', 'projects:write',
    'apikeys:view', 'apikeys:write', 'apikeys:admin',
    'audit:view',
    'users:view', 'users:write', 'roles:view', 'roles:write',
    'clusters:view', 'clusters:manage'
]) AS p
WHERE EXISTS (SELECT 1 FROM roles WHERE name = 'admin')
ON CONFLICT (role_name, permission) DO NOTHING;

-- 默认权限种子：viewer 只读（与原静态角色可访问的页面保持一致）
INSERT INTO role_permissions (role_name, permission)
SELECT 'viewer', p
FROM unnest(ARRAY[
    'dashboard:view', 'quickstart:view',
    'tasks:view', 'training:view', 'pipelines:view',
    'inference:view', 'gateway:view', 'playground:view',
    'models:view', 'experiments:view', 'exports:view',
    'workspaces:view', 'repos:view', 'ide:view', 'ai:view',
    'projects:view', 'apikeys:view', 'clusters:view'
]) AS p
WHERE EXISTS (SELECT 1 FROM roles WHERE name = 'viewer')
ON CONFLICT (role_name, permission) DO NOTHING;

-- 默认权限种子：submit = viewer 只读 + 业务写入（不含删除/阶段流转/系统管理）
INSERT INTO role_permissions (role_name, permission)
SELECT 'submit', p
FROM unnest(ARRAY[
    'dashboard:view', 'dashboard:write', 'quickstart:view',
    'tasks:view', 'tasks:write', 'training:view', 'training:write',
    'pipelines:view', 'pipelines:write',
    'inference:view', 'inference:write', 'gateway:view', 'gateway:write',
    'playground:view', 'playground:use',
    'models:view', 'models:write', 'experiments:view', 'experiments:write',
    'exports:view', 'exports:write',
    'workspaces:view', 'repos:view', 'ide:view', 'ide:write', 'ai:view', 'ai:use',
    'projects:view', 'apikeys:view', 'apikeys:write', 'clusters:view'
]) AS p
WHERE EXISTS (SELECT 1 FROM roles WHERE name = 'submit')
ON CONFLICT (role_name, permission) DO NOTHING;