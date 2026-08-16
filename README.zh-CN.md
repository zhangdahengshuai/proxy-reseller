# Proxy Reseller

代理 IP 配额分销系统。Go 单二进制同时提供公网提取 API(默认 `:8080`)和仅本机可访问的管理后台(默认 `127.0.0.1:8081`),前端资源已嵌入二进制。Redis 是在线配额权威来源;SQLite 提供持久化与审计历史。

## 功能

- **并发安全配额**:Redis 原子扣减,并行负载下不会超卖(集成测试覆盖:20 路并发 × 每路 10 个、总额度 100,总返回严格等于 100)
- **熔断保护**:上游余额低于阈值时自动停止提取服务,避免所有客户请求失败;恢复是人工确认操作,不会自动重启
- **对账工作流**:人工真实余额校准、校准间使用率核算、绿/黄/红提醒周期、每日定时对账
- **审计追溯**:每次提取记录 IP、端口、代理用户名、请求 Key、耗时与结果码;任意 IP 投诉可追溯到具体客户 Key 与提取时间;保留 90 天
- **幂等请求**:短时 `req_id` 去重,避免网络重试重复扣费
- **每 Key 限额**:单次提取上限、请求间隔、国家白名单

## 安全设计

- 管理服务拒绝绑定到 `127.0.0.1` 以外的地址,通过 SSH 隧道访问
- 上游密钥只从环境变量读取:不写数据库、不写日志、不返回客户端;`UPSTREAM_KEY` 为空时拒绝启动
- 代理密码从不落盘,提取明细只保留 IP、端口和代理用户名
- 管理会话使用 JWT,启动时强制 `JWT_SECRET` ≥ 32 位
- `.env`、`data.db`、编译产物与 `web/dist` 均被 .gitignore 排除

## 快速开始

要求:Go 1.22+、Redis 7(建议开启 AOF)、Node 18+(仅重建前端时需要)

```bash
cp .env.example .env
# 填写 UPSTREAM_KEY(上游供应商 API Key)、JWT_SECRET(≥32 位)、
# ADMIN_PASSWORD(仅首次启动,建议 ≥12 位)
go build -o server ./cmd/server
./server
```

通过 SSH 隧道访问管理后台:

```bash
ssh -L 8081:127.0.0.1:8081 user@服务器
# 打开 http://127.0.0.1:8081
```

上游端点通过 `UPSTREAM_URL` 配置(见 `.env.example`)。若供应商没有可验证的余额查询接口,请在后台「系统设置 → 上游真实余额校准」填写控制台当前余额;系统保守扣减此后所有成功提取,每 5 分钟刷新缓存,低于熔断阈值时自动关闭服务。

## 外部 API

| 接口 | 说明 |
|---|---|
| `GET /api/get?key=sk_xxx&num=1&country=US&format=json` | 提取代理 IP |
| `GET /api/balance?key=sk_xxx` | 查询剩余额度 |

支持输出格式 `1`、`2`、`3`、`4`、`json`;可选 `req_id`(30 秒幂等窗口)。`port` 与 `type` 不对外开放。

## 构建与测试

```bash
cd web && pnpm install && pnpm run build && cd ..
go test ./...
go build -o server ./cmd/server
```

测试覆盖:配额一致性、熔断行为、上游失败退款、对账核算。

## 部署

`deploy/` 内含 Nginx(TLS 终止)、systemd 与 Redis 配置样例。面向客户的业务条款模板见 `docs/customer-notice.md`。

## License

MIT — 见 [LICENSE](LICENSE)。
