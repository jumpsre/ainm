# 数据库设计

> 状态：**已确认（2026-12-01，产品经理按建议确认）**。这是逻辑模型；精确的 DDL 与迁移脚本在各里程碑由 Codex 实现，并以本文件和契约为准。

## 1. 约定

- PostgreSQL。主键为 UUID（v7，时间有序）。时间一律 `timestamptz`（UTC）。
- IP 地址用 `inet` 类型并规范化为单地址。
- 状态字段用带 `CHECK` 约束的文本枚举。
- 涉及密钥的字段只存密文（信封加密，密文绑定行 ID）或哈希，列名以 `_enc` / `_hash` 结尾。
- 重要业务表带 `created_at`、`updated_at`；需要并发控制的表带 `version`（乐观锁）。
- 迁移脚本成对提供（升级 / 回滚），在真实 PostgreSQL 上做集成测试。
- 审计表只追加：应用账号对其没有 `UPDATE` / `DELETE` 权限。

## 2. 实体关系概览

```
admins ─< admin_sessions          users ─< devices ─< user_sessions
   │                                │  └─< user_group_members >─ user_groups
   └─< admin_roles >─ roles         │
                                    └─< ip_allocations >─ ip_resources >─ nodes >─ servers ─ xui_panels
                                              │                 │
                                              └─< proxy_credentials >───┘
policies / config_templates ─< template_versions      config_versions (按用户)
traffic_samples → traffic_daily        alerts        audit_logs        outbox
releases ─< release_artifacts          providers     login_logs
```

## 3. 身份与会话

### `users` 终端用户
| 列 | 说明 |
|---|---|
| id | |
| username（唯一，忽略大小写）、email（唯一，可空）、display_name | |
| password_hash、must_change_password | Argon2id |
| status | `active` / `disabled` |
| expires_at | 服务有效期，可空表示不限 |
| device_limit | 设备数量上限 |
| traffic_quota_bytes | 流量配额，可空 |
| disabled_reason、note、last_login_at | |

### `user_groups`、`user_group_members`（P1）
用户组及成员关系；策略可绑定到组。

### `devices` 用户设备
| 列 | 说明 |
|---|---|
| id、user_id | |
| install_id | 客户端随机安装 ID；`(user_id, install_id)` 唯一 |
| public_key | 设备公钥，用于刷新时的持有证明 |
| name、os、arch、client_version | |
| status | `active` / `disabled` / `unbound` |
| last_seen_at、last_ip | 在线状态由 last_seen_at 推导 |

设备上限校验在锁定用户行的事务中进行，避免并发登录超限。

### `user_sessions` 用户会话
| 列 | 说明 |
|---|---|
| id、user_id、device_id | |
| refresh_token_hash | 当前有效的刷新令牌哈希 |
| family_id、generation | 轮换链；旧令牌重放时撤销整个 family |
| expires_at、revoked_at、revoke_reason | |

### `admins`、`roles`、`admin_roles`、`admin_sessions`
- `admins`：username、password_hash、must_change_password、status、totp_secret_enc、totp_enabled_at、totp_last_step（防重放）。
- `admin_recovery_codes`：admin_id、code_hash、used_at。
- `roles`：内置五个角色；`role_permissions` 保存"资源:动作"。
- `admin_sessions`：会话 ID 哈希、创建与最近活动时间、来源 IP、UA、撤销时间。

### `login_logs`
主体类型（用户 / 管理员）、主体 ID（可空）、输入的登录名、结果、失败原因、来源 IP、设备信息、时间。

## 4. 网络资源

### `providers` 供应商（P1）
名称、联系方式、备注。

### `servers` 代理服务器
名称、地区、provider_id、公网 IP 列表、状态、备注。

### `xui_panels` 3x-ui 面板
| 列 | 说明 |
|---|---|
| id、server_id（唯一） | 每台代理服务器一个面板 |
| base_url | 面板地址（含路径），必须为 HTTPS |
| api_token_enc、token_scope | API 令牌密文及其范围（只读同步使用够用的最低范围） |
| panel_version、xray_version | 最近一次探测到的版本 |
| status | `ok` / `unreachable` / `unsupported_version` / `auth_failed` |
| last_sync_at、last_error | 最近同步时间与错误 |

### `nodes` 代理节点
| 列 | 说明 |
|---|---|
| id、name、group_name | |
| kind | `xui`（从 3x-ui 同步）/ `imported`（手工导入） |
| server_id、xui_inbound_id、xui_inbound_tag | 3x-ui 同步节点必填；对应面板中的入站 |
| assurance | `managed`（每用户凭据，可撤销）/ `low`（共享凭据：手工导入节点，以及 3x-ui 中的 SOCKS / HTTP 入站） |
| protocol | `vless` / `vmess` / `trojan` / `shadowsocks` / `socks5` / `http` |
| server_address、server_port | 客户端连接地址 |
| entry_ip | 入口 IP（解析结果） |
| transport | JSON：传输层与 TLS 参数（非敏感） |
| secret_enc | 低保障节点的共享认证参数（密文）；其余为空 |
| status | `enabled` / `disabled` |
| expires_at | |
| last_probe_at、last_probe_status、last_latency_ms、last_egress_ip | |

### `ip_resources` IP 资源
| 列 | 说明 |
|---|---|
| id | |
| address | `inet`，全局唯一 |
| ip_version | 4 / 6 |
| country、region、city、asn、isp、ip_type | ip_type：住宅 / 机房 / 移动等 |
| provider_id、node_id | |
| bind_address | 该出口在服务器上的本机地址（云主机上可能与公网地址不同），用于核对 3x-ui 中的出站绑定 |
| measured_egress_ip、last_checked_at | 最近实测出口 |
| status | `pending_check` / `available` / `allocated` / `maintenance` / `abnormal` / `disabled` / `expired` |
| allocation_mode | `exclusive` / `shared` |
| purchased_at、expires_at、cost_amount、cost_currency | |
| note | |

"使用中"是由在线统计推导的展示状态，不单独存储。

### `ip_checks` IP 检测历史
ip_id、时间、结果、实测出口、延迟、错误信息。

### `ip_allocations` 分配
| 列 | 说明 |
|---|---|
| id、user_id、ip_id、node_id | |
| mode | 与 IP 的 allocation_mode 一致（复合外键约束） |
| status | `pending` / `active` / `revoking` / `revoked` / `expired` / `failed` |
| is_default | |
| starts_at、expires_at | |
| credential_id | 绑定的代理凭据 |
| replaces_allocation_id | 更换 IP 时指向旧分配 |
| allocated_by、revoked_by、revoked_at、revoke_reason | |

关键约束：

```sql
-- 独享 IP 同一时间至多一条占用态分配（含下发中、撤销中）
CREATE UNIQUE INDEX uq_alloc_exclusive ON ip_allocations (ip_id)
  WHERE mode = 'exclusive' AND status IN ('pending', 'active', 'revoking');

-- 每个用户至多一个默认 IP
CREATE UNIQUE INDEX uq_alloc_default ON ip_allocations (user_id)
  WHERE is_default AND status = 'active';

-- 同一用户不重复持有同一 IP
CREATE UNIQUE INDEX uq_alloc_user_ip ON ip_allocations (user_id, ip_id)
  WHERE status IN ('pending', 'active', 'revoking');
```

### `proxy_credentials` 可分配的代理凭据
| 列 | 说明 |
|---|---|
| id、node_id | |
| source | `xui`（从 3x-ui 同步）/ `manual`（管理员手动添加） |
| xui_panel_id、xui_inbound_id、xui_email | 同步凭据在 3x-ui 中的定位；三者组合唯一 |
| secret_enc | UUID 或密码的密文（需要下发给客户端，故可解密） |
| upstream_enabled、upstream_expires_at、upstream_quota_bytes | 同步到的上游状态；手动凭据为空 |
| upstream_state | `ok` / `disabled` / `expired` / `depleted` / `missing`（上游已不存在）/ `unknown`（手动） |
| last_synced_at | |
| purpose | `user`（可分配）/ `probe`（出口探测专用） |
| note | |

分配通过 `ip_allocations.credential_id` 引用凭据。独享模式下一个凭据同一时间至多一条占用态分配（部分唯一索引）。

回收确认记录在分配上：`upstream_disabled_seen_at`（同步看到已禁用）或 `upstream_disabled_attested_by / _at`（管理员对手动凭据的声明）。

## 5. 配置与策略

### `policies` 网络策略
名称、DNS、代理模式、分流规则、保护策略、重连策略、检测策略（结构化 JSON，按契约校验）、是否默认。

### `policy_bindings`
策略绑定到用户或用户组；用户级优先于组级，组级优先于默认。

### `config_templates`、`template_versions`（P1）
模板及其不可变版本、校验结果、发布人、发布时间；支持回滚到历史版本（以新版本号重新发布）。

### `config_versions` 用户配置版本
| 列 | 说明 |
|---|---|
| user_id、version | 每用户单调递增 |
| content_hash | 配置内容摘要，用作 ETag |
| reason | 触发原因（分配变更、策略变更、凭据轮换等） |
| created_at | |

配置包本身在请求时按"用户 + 设备"实时生成并签名，不落库保存明文凭据。

### `config_acks`
设备对某配置版本的应用回执（成功 / 失败及原因），用于更换 IP 流程。

## 6. 流量与告警

### `traffic_samples`
来源（`xui` / `client`）、凭据或设备、节点、时间窗口、上行与下行字节增量。3x-ui 返回的是累计值，采集时保存上次读数并换算为增量，累计值回退（被重置）时按从零计。保留期短，定期汇总后清理。

### `traffic_daily`
按天聚合：用户、IP、节点、来源、上行、下行。月统计由日表汇总。`xui` 与 `client` 来源分开存放，配额只用 `xui`。

### `alerts`
类型、级别、对象、内容、状态（未处理 / 已确认 / 已解决）、首次与最近发生时间、处理人。

## 7. 版本发布（P1）

### `releases`、`release_artifacts`
- `releases`：类别（客户端 / 内核）、版本号、最低兼容版本、更新说明（中 / 英）、状态（草稿 / 已发布 / 已撤回）、发布人与时间。
- `release_artifacts`：release_id、os、arch、包格式、下载地址、大小、sha256、签名。`(release_id, os, arch, format)` 唯一。

## 8. 审计与可靠事件

### `audit_logs`
| 列 | 说明 |
|---|---|
| id、occurred_at | |
| actor_type、actor_id、actor_name | 管理员 / 系统 / 用户 |
| action、resource_type、resource_id | |
| before、after | JSON；写入前按字段白名单脱敏，不含任何凭据 |
| source_ip、request_id、result | |

### `outbox`
事务内写入的待处理事件（通知客户端、产生待办、产生告警）。业务变更与事件在同一事务提交，由后台任务投递并支持重试，保证"数据库已改但通知未发"的情况可以自愈。

### `idempotency_keys`
写接口的幂等键与请求摘要，防止重复提交造成重复分配。

## 9. 客户端本地数据库（SQLite）

| 表 | 内容 |
|---|---|
| `settings` | 语言、主题、连接模式、自动连接等偏好 |
| `config_cache` | 最近一份验签通过的配置包原文、签名、版本、租约到期时间、最近可信时间。代理凭据部分用存放在系统凭据库中的密钥加密 |
| `apps` | 应用启动项：类型、路径、工作目录、参数、网络策略 |
| `diag_results` | 检测项结果、数据来源、检测时间 |
| `logs_connection` / `logs_diag` / `logs_app` | 三类日志，按大小与天数轮转，写入前脱敏 |
| `notifications` | 通知中心条目 |
| `system_changes` | 客户端对系统做的修改记录（系统代理等），用于异常退出后的恢复 |

密码不落盘；刷新令牌与设备私钥只存系统凭据库。

## 10. 备份与保留

- 每日 `pg_dump` 全量备份并加密，保留周期与异地存放；提供恢复脚本和恢复演练步骤。
- 数据加密主密钥不进入数据库备份，单独保管。
- 保留期建议：登录日志 180 天，审计日志 2 年，流量采样 7 天，日流量 2 年。
