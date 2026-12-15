# `prag-frame` 开发与复盘手册（DEV_HANDBOOK）

> **文档说明**：本手册用于沉淀 `prag-frame` 从零研发过程中的所有核心架构决策、开发环境排障、编码疑问解答以及每关 Code Review 发现的实战暗坑，方便事后系统性复盘与长期查阅。后续第 2 关 ~ 第 12 关的所有问题与评审结论将持续追加至本手册。

---

## 目录索引

- [第一章：架构设计与核心概念复盘（Q1 ~ Q5）](#第一章架构设计与核心概念复盘q1--q5)
- [第二章：开发环境与工具链排障记录（Q6）](#第二章开发环境与工具链排障记录q6)
- [第三章：第 1 关（`errors` 统一错误包）编码问答与 Code Review 复盘（Q7 ~ Q12）](#第三章第-1-关errors-统一错误包编码问答与-code-review-复盘q7--q12)
- [第四章：后续关卡复盘记录（持续更新）](#第四章后续关卡复盘记录持续更新)

---

## 第一章：架构设计与核心概念复盘（Q1 ~ Q5）

### Q1：什么是编译期依赖注入（Wire），为什么选它而不是手写或反射 DI？

| 装配方式 | 实现原理 | 核心优缺点 |
| :--- | :--- | :--- |
| **纯手写组装** | 在 `main.go` 手写几十行 `NewA -> NewB -> NewC` | 直观但业务模块增多后初始化顺序与 `defer close` 极易写乱，改参数牵一发动全身 |
| **运行时反射注入**（如 Spring / Uber Fx） | 启动时通过 `reflect` 动态扫描并注入 | 存在黑盒魔法，漏注依赖或循环依赖要到**上线启动才 Panic**，IDE 无法直接跳转到定义 |
| **编译期注入（`google/wire`）** | 声明 `ProviderSet` 配方，执行 `make wire` 生成 `wire_gen.go` | **兼得鱼与熊掌**：自动算依赖拓扑、编译前拦截缺依赖/循环依赖、生成 100% 零反射普通 Go 代码，且自动按**初始化逆序**串联 `cleanup()` 释放连接 |

* **框架解耦原则**：`prag-frame` 内核本身不绑定 Wire，所有组件均是标准 `NewXxx(...)` 函数；Wire 仅用于脚手架生成的业务工程组装，随时可无痛退回纯手写。

---

### Q2：什么是 DTO？为什么要严格拆分 DTO、DO、PO？

在四层架构（`cmd -> server -> service -> biz <- data`）中，同一个业务实体在不同层有三种职责边界：

| 名称 | 全称 | 所在位置 | 核心职责 |
| :--- | :--- | :--- | :--- |
| **DTO** | Data Transfer Object（数据传输对象） | `api/`（由 `service` 层收发） | 对外接口契约：定义 JSON 字段名、Protobuf 编号、参数校验与脱敏裁剪 |
| **DO** | Domain Object（领域业务对象） | `internal/biz/` | 纯粹服务于核心业务逻辑计算，**零 `gorm` / `json` / `http` 第三方包袱** |
| **PO** | Persistent Object（数据库持久化对象） | `internal/data/` | 映射数据库表结构（携带 `gorm:"column:..."`、`deleted_at` 等存储细节） |

* **混用同一个 `struct` 的三大事故**：
  1. **安全事故**：数据库新增敏感字段（如 `password_hash`、`risk_level`）忘记加 `json:"-"`，直接通过接口泄漏给前端。
  2. **改库即炸接口**：重构表字段名直接破坏对外 JSON/RPC 协议。
  3. **架构腐化**：核心业务逻辑层（`biz`）被特定 ORM 和传输协议绑死。
* **标准流转链路**：`service` 层负责 **`DTO <-> DO`** 转换，`data` 层负责 **`DO <-> PO`** 转换。

---

### Q3：如何专业地测试与压测微服务框架性能？

1. **第一层：Go 原生微基准压测（测框架自身损耗）**
   ```bash
   go test -bench=. -benchmem -cpu=1,4,8 ./...
   ```
   * 重点关注 `ns/op`（单次开销）、`B/op` 与 `allocs/op`（低堆分配才能减少高并发下 GC 停顿毛刺），以及 `b.RunParallel` 下的多核锁竞争表现。
2. **第二层：端到端网络极限压测（测吞吐与过载保护）**
   * HTTP 使用 `wrk` / `oha`，gRPC 使用 `ghz`。
   * 重点看 **QPS**、**P99 尾延迟**（比平均耗时关键 10 倍），以及超大并发打爆阈值时 `ratelimit` 是否能精准返回 `429` 保证进程不 OOM、压测停止后瞬间恢复。
3. **第三层：`pprof` 火焰图瓶颈定位**
   ```bash
   go tool pprof -http=:6060 http://127.0.0.1:9090/debug/pprof/profile?seconds=30
   ```
   * 结合 `/debug/pprof/heap` 与 `/debug/pprof/goroutine` 快速定位 CPU 热点、内存泄漏或协程阻塞。

---

### Q4：Prometheus + Grafana 监控应该放框架层还是留给业务服务？

* **结论**：**必须在框架层统一内置技术监控标准，业务服务 0 代码享受基础监控，仅按需添加纯业务指标**。
* **三大核心原因**：
  1. **指标命名统一，Grafana 大盘全服务复用**：框架在 `middleware/metrics` 按云原生 **RED 规范**（Rate 请求量、Errors 错误率、Duration 耗时直方图 + In-Flight 并发数）统一输出标准指标与标签（`kind`, `operation`, `code`, `reason`）。
  2. **防止高基数打爆 Prometheus 内存**：由框架路由层强制上报路由模板（如 `GET /users/{id}`），严禁把带真实用户 ID 的原始 URL 当成指标标签。
  3. **微内核零污染**：核心层仅引入极轻量的 `go.opentelemetry.io/otel` 纯 API（未注入实现时零内存分配 No-Op）；Exporter 与 Go Runtime 指标封装在独立子模块 `contrib/metrics/prometheus`。

---

### Q5：生产级微服务架构自审的 8 大暗坑与防御设计

1. **公网安全隔离**：引入独立内网运维端口 `transport/ops`（默认 `:9090`），专门承载 `/healthz`、`/readyz`、`/metrics` 和可选 `pprof`，避免与业务端口（`:8000`）混用导致指标泄漏或被刷爆 CPU。
2. **K8s 零损摘流与防死锁停机**：收到 `SIGTERM` 后先将 `/readyz` 置为 `503` 并从注册中心摘除，等待 `DrainTimeout` 摘流窗口结束再关闭 Server；gRPC 停机用 `select` 包装 `GracefulStop()` 与 `ctx.Done()`，超时自动降级强制 `Stop()`。
3. **免 `.proto` 约束的泛型双协议统一**：利用 Go 1.22+ 泛型 `http.Handle[Req, Resp]`，让 HTTP 业务方法签名与 gRPC Unary 方法签名完全一致（`func(ctx, *Req) (*Resp, error)`），共享同一套中间件链。
4. **防嵌套事务连接池死锁**：`contrib/orm/gorm` 的 `InTx(ctx, fn)` 必须先检查 `ctx` 是否已有活跃事务句柄，若有则复用当前事务，严禁二次向连接池申请新连接。
5. **防弱网误熔断**：错误体系明确区分客户端错误/取消（`4xx` 与 `499 ClientClosed`）与服务端系统故障（`5xx`），熔断器只统计 `IsServerFault(err) == true` 的请求。
6. **热配置并发安全与密钥防泄漏**：热更新配置使用 `sync/atomic.Pointer[T]` 无锁读取；敏感字段封装 `config.Secret` 类型（实现 `slog.LogValuer` 固定脱敏输出 `***REDACTED***`）。
7. **微内核依赖洁癖**：核心 `go.mod` 不引入 GORM、Redis、Etcd、Prometheus Exporter 等重型实现，全部下沉 `contrib/*` 独立子模块。
8. **中间件零闭包分配**：在路由注册期预编译全局中间件与路由级 `Selector` 中间件为单条函数链，请求期零动态闭包分配。

---

## 第二章：开发环境与工具链排障记录（Q6）

### Q6：`go get` 报错 `verifying module: invalid GOSUMDB: malformed verifier id`

* **现象**：在执行 `go get google.golang.org/grpc` 时，校验模块签名报错 `invalid GOSUMDB: malformed verifier id`。
* **根因**：`go env` 全局配置中将旧公司私有仓库域名误填进了 `GOSUMDB`：
  * **`GOSUMDB`** 负责校验**公网开源包**哈希签名，值必须带公钥或使用 Go 内置公钥的官方域名。
  * 私有仓库域名只需要填在 **`GOPRIVATE`** 中（用于跳过代理与校验），不能填入 `GOSUMDB`。
* **解决方案**：
  ```bash
  # 清理废弃的私有仓库配置
  go env -u GOPRIVATE
  # 将开源包校验源设为国内可直连的官方镜像
  go env -w GOSUMDB=sum.golang.google.cn
  ```
* **环境补充经验**：
  * 注意区分 GoLand 配置的现代 Go SDK（如 `~/go/go1.27.3/bin/go`）与系统终端 `PATH` 中旧版 Homebrew Go（如 `1.19.5`），执行构建/测试时需确保使用 Go `1.22+` 工具链。
  * 在 `.gitignore` 中及时忽略 `.idea/`、`.vscode/`、`*.test`、`*.out` 等本地文件。

---

## 第三章：第 1 关（`errors` 统一错误包）编码问答与 Code Review 复盘（Q7 ~ Q12）

> 对应文件：[errors.go](file:///Users/fuyunpeng/project/prag-frame/errors/errors.go)、[codes.go](file:///Users/fuyunpeng/project/prag-frame/errors/codes.go)、[types.go](file:///Users/fuyunpeng/project/prag-frame/errors/types.go)、[errors_test.go](file:///Users/fuyunpeng/project/prag-frame/errors/errors_test.go)

### Q7：私有字段 `cause error` 的设计目的是什么？

1. **物理级防泄密**：首字母小写使其在 `encoding/json` 序列化给前端时天然隐身，不会把底层内网 IP、SQL 语句等敏感信息暴露出去。
2. **对内全透明排障**：在 `Error() string` 中拼接 `e.cause`，服务端日志可以完整保留根因现场。
3. **打通标准库错误链**：配合 `Unwrap() error { return e.cause }`，让 Go 标准库的 `errors.Is` / `errors.As` 可以穿透业务错误包装直达底层原始错误（如 `sql.ErrNoRows`）。

---

### Q8：gRPC 隐式接口 `GRPCStatus() *status.Status` 如何实现双协议无损往返？

* **底层机制**：`google.golang.org/grpc/status.FromError(err)` 内部会自动断言 `interface{ GRPCStatus() *status.Status }`（Duck Typing）。只要 `*Error` 实现该方法，gRPC 服务端无需任何额外拦截器即可自动携带结构化状态发出。
* **携带业务字段技巧**：gRPC 原生 `status.Status` 只有 `Code` 和 `Message`，因此用 Google 官方标准载荷 `&errdetails.ErrorInfo{Reason: e.Reason, Metadata: maps.Clone(e.Extensions)}` 挂载业务原因与扩展信息，接收端在 `FromError` 中遍历 `gs.Details()` 提取并无损还原。

---

### Q9：为什么 `clone()` 拷贝 `Extensions` 必须用 `maps.Clone`？

* **并发安全**：Go 的 `map` 本质是引用类型。若浅拷贝 `Extensions: e.Extensions`，派生错误与全局哨兵错误（如 `var ErrUserNotFound = errors.NotFound(...)`）会共享同一份底层 map；高并发下调用 `WithExtension` 会直接引发 `concurrent map writes` 崩溃。使用标准库 `maps.Clone` 即可保证 `*Error` 的不可变性（Immutability）。
* **零分配优化**：`NewError` 初始化时 `Extensions` 保持为 `nil` 而非空 `map[string]string{}`，配合 `json:"extensions,omitempty"`，让无扩展字段的报错达到 **`0 allocs/op`**（实测 `BenchmarkNewError` 仅 `1.572 ns/op`、`0 B/op`）。

---

### Q10：`types.go` 文件的作用与边界是什么？

* **架构守门**：避免 `internal/biz` 业务层为了传 `404`/`400` 而违规 `import "net/http"` 或硬编码魔法数字，直接用 `errors.NotFound(...)` 等语义构造函数表达意图。
* **完整工具集**：集中提供 11 组常用 HTTP/RPC 语义错误构造、格式化构造与 `IsXxx` 判断函数，以及熔断器专用的 `IsServerFault(err)`（仅 `Code >= 500` 返回 `true`）。

---

### Q11（重点复盘）：为什么 `FromError` 必须把 `errors.As` 放在 `status.FromError` 之前？

```go
func FromError(err error) *Error {
    if err == nil {
        return nil
    }
    // 1. 优先直通：本进程自己的 *Error 原指针返回
    var target *Error
    if stderrors.As(err, &target) {
        return target
    }
    // 2. 上下文取消/超时分类（499 / 504）
    // 3. 跨网络 gRPC wire error 拆包（status.FromError）
    // 4. 其他普通错误兜底（500 + WithCause）
}
```

* **原因**：恰恰因为我们自己的 `*Error` 实现了 `GRPCStatus()` 方法，如果把 `status.FromError(err)` 排在前面，它也会把本进程内的 `*Error` 误认为 gRPC 错误，强行拉去走一遍 Protobuf 打包再拆包，引发三大问题：
  1. **私有 `cause` 当场洗丢**（Protobuf 不会打包私有 `cause`）；
  2. **非标 HTTP 状态码失真**（例如 `422` 经 `ToGRPCCode -> Unknown -> FromGRPCCode` 会被篡改为 `500`）；
  3. **性能白白劣化 300+ 倍**（从 `~2 ns / 0 allocs` 退化为 `~744 ns / 31 allocs`）。

---

### Q12（重点复盘）：三方库 / gRPC 错误本身没有 `cause` 字段，为什么转换时还要调用 `.WithCause(err)`？

* **视角转换**：`.WithCause(err)` 不是去读取三方错误里有没有叫 `cause` 的字段，而是**把外部传入的整个三方错误对象本身，装进我们自己 `Error.cause` 这个内胆槽位里**。
* **核心价值**：如果不加 `.WithCause(err)`，`NewError(500, "UNKNOWN", err.Error())` 就把活的 `error` 对象退化成了一段死字符串，会彻底剪断 Go 标准库的 `Unwrap` 链条：
  * 加上 `.WithCause(err)` 后，上层依然可以通过 `errors.Is(ret, io.EOF)` 或 `errors.As(ret, &mysqlErr)` 一路穿透识别底层原始错误类型。

---

### 附：第 1 关 Code Review 其他易错边界清单

1. **`FromError(nil)` 必须首行返回 `nil`**：因为 `status.FromError(nil)` 会返回 `(OK, true)`，若不拦截会错误构造一个非 nil 的 `200` 错误。
2. **`FromGRPCCode` 映射要全**：需覆盖全部 17 个 gRPC 状态码，特别注意不要漏掉 `codes.Unauthenticated -> http.StatusUnauthorized (401)`。
3. **Go 接口类型化 `nil` 陷阱**：`var nilErr *Error` 赋值给 `error` 接口后 `target != nil`，因此在 `Is(target error)` 中断言 `t, ok := target.(*Error)` 后必须同时检查 `e != nil && t != nil`。

---

## 第四章：后续关卡复盘记录（持续更新）

* **第 2 关：`metadata/` 与 `transport/` 核心契约包** *(待完成与 Review 后补充)*
* **第 3 关 ~ 第 12 关**：*(随进度持续追加)*
