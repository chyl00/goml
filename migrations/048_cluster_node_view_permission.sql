-- 048 管理员“节点与算力”页面查看权限（clusters:nodes:view）
-- 仅默认授予 admin；其他角色可在角色权限页按需分配。
INSERT INTO role_permissions (role_name, permission)
SELECT 'admin', 'clusters:nodes:view'
WHERE EXISTS (SELECT 1 FROM roles WHERE name = 'admin')
ON CONFLICT (role_name, permission) DO NOTHING;