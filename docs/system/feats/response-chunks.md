# 流式响应块保留与回放

> Parent: [../index.md](../index.md)
> Audience: developer — 开发和演进项目的人或 agent
> Genre: feat — 功能的用途、形态与行为边界
> Persistence: durable — 随功能长期维护
> Describes: target — 约定管理员和调用方可观察的行为
> Visibility: public — 他人可读，避免写入本机环境
> Maintain: living — 持续更新，保持内容有效

管理员排查流式响应中断时，可以对照近期成功与失败请求的响应块，避免长期积累逐帧记录。

## 存储策略

- 在系统存储设置中开启「存储流式响应块」，再开启「响应块」自动清理并选择「最近 1 小时」。记录开关控制新数据写入，清理策略对已存数据独立生效。
- 每 5 分钟按当前策略检查一次。请求和每次渠道执行各自按创建时间计算，超过 1 小时的响应块在下一次清理时删除，包括切换前保存的响应块。标记保留的追踪及关联执行豁免。
- 每轮开始时从数据库读取策略，跳过尚未结束的请求和执行。清理响应块时保留结束时间与耗时，请求行、请求体、聚合响应体和用量由各自的策略管理。
- 切回「按天设置」后沿用原天数和全局清理计划。手动清理仍按输入的天数执行。
- 在请求详情中查看发给客户端的响应块，在执行详情中查看渠道上游的响应块。请求结束时，已打开的详情页重新获取执行记录。
- 客户端未开启流式响应、渠道强制使用流式响应时，仍可查看执行中保存的响应块。执行失败且没有聚合响应体时，只提供响应块入口。

## 维护与验证

- 策略与接口位于 `internal/server/biz/system.go`、`internal/server/gql/system.graphql`。旧配置缺少 `keep_one_hour` 时沿用按天清理。
- 调度与清理位于 `internal/server/gc/` 下的 `gc.go`、`gc_internal.go`、`gc_bodies.go`。
- 设置和回放入口位于 `frontend/src/features/system/components/storage-policy-settings.tsx`、`frontend/src/features/requests/components/request-detail-content.tsx`。
- `internal/server/biz/system_test.go` 和 `internal/server/biz/request_terminal_chunks_test.go` 覆盖策略读写与渠道分片回放。
- `internal/server/gc/gc_bodies_test.go` 覆盖跨实例切档、独立过期、追踪保留、结束时间与外存写入期间的清理行为。
- Schema migration、data migration、fixture 影响均无。相关提交尚无。
