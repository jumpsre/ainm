# M3l 报告：审计按请求 ID 搜索、部署变体入库、未签名安装说明

> 计划：`docs/plan/M3l-plan.md`（产品经理 2026-12-11 批准，D-020）。

## 1. 结果

| 任务 | 负责 | 提交 | 审核 |
|---|---|---|---|
| M3l-BE 后端：`object_or_request_id`、迁移 0011 | Codex | `08ab6c1` | 自动审核 PASS，2 条 P3 |
| M3l-DP 部署：nginx 变体、模板、说明、检查脚本 | Codex | `538e31e` | 自动审核 PASS，3 条 P3；两条未验证项由主控实测补齐 |
| M3l-FE 后台：搜索、详情按钮、手机即时提示 | Claude | `ebc374b` | 自动审核 PASS，3 条 P3；两条未验证项由主控核对补齐 |
| M3l-RP 安装说明与本报告 | Claude | 本提交 | — |

契约变更（`admin-v1.yaml`、`09-api-contract.md`）在冻结前做过独立审核：没有 P0、P1；两条 P2（"规范形式"的含义、导出忽略该参数）和几条 P3 已写进契约后再冻结。

## 2. 审计按请求 ID 搜索

**接口：** `GET /audit-logs?object_or_request_id=<UUID>`，返回对象 ID 或请求 ID 等于它的记录。

- 输入先转成小写规范形式，再和库里的值做等值比较。SQL 是 `(resource_id = $n OR request_id = $n)`，比较的列上不包任何函数，两个新索引能用上。
- 可以和其他筛选组合（AND）；同时带 `resource_id` 时取交集。
- 空值、前后带空格、不是 UUID 时返回 400 `VALIDATION_FAILED`。
- 导出接口忽略这个参数，契约已写明。

**迁移 0011：** 为 `audit_logs.resource_id`、`audit_logs.request_id` 各建一个普通 btree 索引；down 删除。

**后台：**
- 审计搜索框（桌面和手机面板）改为"对象 ID 或请求 ID"。
- 详情抽屉里请求 ID 一行加了复制按钮和"查看这个请求的全部记录"。点击后清掉其他筛选，只按这个请求 ID 搜索，并关闭抽屉。
- 两个复制按钮的名称分别是"复制对象 ID""复制请求 ID"，读屏能区分。
- 手机面板里 ID 格式不对，输入时就标红提示，不用等点"查看结果"（修掉 M3k 遗留 P3）。
- 手机上生效的筛选标签显示 ID 前 8 位，例如"对象 ID 或请求 ID：01a262dd"。
- 带 ID 搜索时，导出提示改为"导出只按时间范围和动作筛选……"。

**测试：**
- 后端：真实 PostgreSQL，覆盖按请求 ID 和对象 ID 命中、和 result、时间、resource_id 组合、大写输入、非法值、空值和空格、翻页不重复不遗漏，以及迁移 up、down、再 up。
- 单元：新增 `m3l.test.tsx` 3 个用例；已有用例只改了标签名和参数名。共 21 个文件、320 个用例通过。
- 端到端（浅色、深色、手机）：用这次回收操作的真实记录验证。
  - 按分配的 ID 搜索：行数等于接口返回数，其中有创建和回收两条。
  - 打开回收那条的详情，点"查看这个请求的全部记录"：行数等于该请求的记录数。
  - 手机面板输入错误 ID：立即标红提示。
  - axe 无障碍检查通过。

## 3. 部署变体入库

- `deploy/compose/compose.nginx.yaml`、`Caddyfile.nginx`：宿主机 nginx 在前、Caddy 只听 `127.0.0.1`。用 `COMPOSE_FILE=compose.yaml:compose.nginx.yaml` 启用。
- `deploy/nginx/ainm.conf.example`：三个站点的 nginx 模板。
- `deploy/compose/README.md`：
  - `create-superadmin` 改成 `docker compose exec` 形式；
  - 写明初始密码登录、改密后要删除；
  - 增加"放在宿主机 nginx 后面"和"原地升级与回滚"两节。
- `deploy/compose/check-config.sh`：离线渲染直连版和 nginx 版配置，检查 Caddy 只绑定回环地址。

**与节点现行配置是否等价（主控实测）：**
- 在节点上只读渲染对比：除临时目录造成的 build 路径不同外，只多了 caddy 的 `EDGE_GATEWAY=172.28.71.1`，值与现在写死的相同。
- 用锁定版本的 `caddy:2.11.9-alpine` 把两份 Caddyfile 转成 JSON：只差 `172.28.71.1/32` 对 `172.28.71.1`，是同一个范围。
- nginx 模板在 `nginx:1.30-alpine` 下 `nginx -t` 通过（填入测试证书并启用 Cloudflare 段）。节点上是 nginx 1.30.7。

节点**还没有**切换到仓库里的文件，这一步需要另行授权（计划 3.3）。

## 4. 客户端不签名

- 决定记为 D-020，`docs/OPEN-QUESTIONS.md` 的 Q6 已更新。
- 新增 `docs/user/install.md`：
  - 下载来源，以及用 `SHA256SUMS` 核对文件；
  - macOS：系统设置 → 隐私与安全性 → "仍要打开"；macOS 15 起右键"打开"已不能绕过拦截；
  - Windows：SmartScreen 点"更多信息 → 仍要运行"；
  - Linux：deb 和 tar.gz 两种装法。
- 修改已发布的 v0.1.1 Release 说明需要另行授权，这次没有改。

## 5. 偏差

- 计划只要求一个"查看全部记录"按钮。实现时同时给请求 ID 加了复制按钮，并把复制按钮的名称改成带上复制对象，否则两个按钮同名。

## 6. 遗留（P3，不阻塞）

- 部署说明：
  - 原地升级在交互式 shell 里用了 `set -eu -o pipefail`，任一命令失败会退出当前 SSH 会话；
  - "切到维护状态"没写具体做法；
  - 没说明 backup 服务的镜像不随升级重建。
- 后端：`uuid.Parse` 还接受花括号、`urn:uuid:` 和不带连字符的写法，契约已写明以 36 位带连字符为准；组合测试没覆盖 `actor_id`、`action`、`resource_type`，这些走的是同一段 AND 拼接。
- 前端：带 ID 搜索时的导出提示是通用文字，没有点名 ID。
- 桌面审计筛选栏在 Safari、Firefox 上可能折成两行（M3k 遗留），没有这两种浏览器的验证环境。

## 7. 未验证

- 安装说明里 macOS、Windows 的步骤没有在实机上走过，是按苹果和微软的官方文档写的。
- 生产环境登录后的实际搜索要请产品经理在后台验证，因为生产上没有测试管理员。

## 8. 截图

`docs/m3l/screenshots/`，来自端到端测试截图运行：
- `after-light-audit-request(-zh)`、`after-dark-audit-request(-zh)`：桌面按请求 ID 搜索的结果；
- `after-phone-audit-request(-zh)`：手机上的结果和筛选标签；
- `after-phone-audit-id-panel(-zh)`：手机面板里输入错误 ID 时的即时提示；
- `after-light-audit-filter-bar-zh`、`after-phone-audit-filters-panel-zh`：新的搜索框占位文字。
