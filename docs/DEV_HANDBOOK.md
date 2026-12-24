# `prag-frame` 开发者手册与底层原理复盘（DEV_HANDBOOK）

> **文档定位**：本手册不仅记录 `prag-frame` 从零研发过程中的编码问答（Q&A）与环境排障，更系统沉淀了**导师重点强调的开发注意事项（铁律）、Go 运行时底层原理（内存布局/逃逸/接口机制）以及分布式系统生产级防御原理**。
> 每条重点均遵循 **【问题/现象 → 开发注意事项 → 背后底层原理】** 的结构编排，后续关卡持续追加更新。

---

## 目录索引

- [第一章：架构设计与分布式系统底层原理（Q1 ~ Q4 + 生产环境 9 大暗坑原理解析）](#第一章架构设计与分布式系统底层原理)
- [第二章：Go 语言底层机制与框架编码通用注意事项（Go 内功 6 讲）](#第二章go-语言底层机制与框架编码通用注意事项)
- [第三章：第 1 关（`errors` + 环境基线）实战问答与 Code Review 复盘（Q5 ~ Q11）](#第三章第-1-关errors--环境基线实战问答与-code-review-复盘)
- [第四章：第 2 关（`metadata/` 与 `transport/`）开发注意事项与设计原理解析](#第四章第-2-关metadata-与-transport-开发注意事项与设计原理解析)
- [第五章：第 3 关（`log/` 上下文日志内核）注意事项、问答与复盘（Q20 ~ Q36）](#第五章第-3-关log-上下文日志内核注意事项问答与复盘q20--q36)
- [第六章：后续关卡复盘预留区（第 4 关 ~ 第 12 关）](#第六章后续关卡复盘预留区第-4-关--第-12-关)

---

## 第一章：架构设计与分布式系统底层原理

### Q1：什么是编译期依赖注入（Wire），为什么选它而不是手写或反射 DI？

| 装配方式 | 实现原理 | 核心优缺点 |
| :--- | :--- | :--- |
| **纯手写组装** | 在 `main.go` 手写几十行 `NewA -> NewB -> NewC` | 直观但业务模块增多后初始化顺序与 `defer close` 极易写乱，改参数牵一发动全身 |
| **运行时反射注入**（如 Spring / Uber Fx） | 启动时通过 `reflect` 动态扫描类型与构造函数并装配 | 存在黑盒魔法：漏注依赖或循环依赖要到**上线启动才 Panic**，IDE 无法直接跳转到定义 |
| **编译期代码生成（`google/wire`）** | 声明 `ProviderSet` 配方，执行 `make wire` 静态生成 `wire_gen.go` | **兼得鱼与熊掌**：编译前静态拓扑排序并拦截缺依赖/循环依赖，生成 100% 零反射普通 Go 代码 |

* **开发注意事项**：
  1. 凡是持有连接池或后台协程的构造函数（如 DB、Redis、Tracer），应返回 `(T, func(), error)` 三元组，由 Wire 自动串联成**初始化严格逆序**的 `cleanup()` 释放链（先停上层服务、最后关底层连接池），杜绝连接泄漏。
  2. `prag-frame` 内核本身**绝不依赖 Wire**，所有组件均是标准 `NewXxx(...)` 函数；Wire 仅用于业务工程组装，随时可无痛退回纯手写。

---

### Q2：什么是 DTO？为什么要严格拆分 DTO、DO、PO？

在四层架构（`cmd -> server -> service -> biz <- data`）中，同一业务实体在不同边界承担三种完全不同的职责：

| 名称 | 全称 | 所在位置 | 核心职责 |
| :--- | :--- | :--- | :--- |
| **DTO** | Data Transfer Object（数据传输对象） | `api/`（由 `service` 层收发） | 对外接口契约：定义 JSON 字段名、Protobuf 编号、参数校验与敏感字段裁剪 |
| **DO** | Domain Object（领域业务对象） | `internal/biz/` | 纯粹服务于核心业务逻辑计算，**零 `gorm` / `json` / `http` 第三方标签包袱** |
| **PO** | Persistent Object（数据库持久化对象） | `internal/data/` | 映射数据库表结构（携带 `gorm:"column:..."`、`deleted_at` 等存储细节） |

* **开发注意事项（混用同一个 `struct` 的三大事故）**：
  1. **安全事故**：数据库表新增敏感字段（如 `password_hash`、`risk_level`）忘记加 `json:"-"`，接口直接把隐私序列化泄漏给前端。
  2. **改库即炸接口**：重构表字段名或拆表，直接破坏对外 JSON/RPC 协议导致调用方崩溃。
  3. **架构腐化**：核心 `biz` 业务层被特定 ORM 和传输协议绑死，无法独立单测与复用。
* **标准流转链路**：`service` 层负责 **`DTO <-> DO`** 转换，`data` 层负责 **`DO <-> PO`** 转换；`data` 层实现 `biz` 层定义的 `Repo` 接口（依赖倒置）。

---

### Q3：如何专业地测试与压测微服务框架性能？

* **三层压测体系**：
  1. **第一层：Go 原生微基准压测（测框架自身微秒级损耗）**：
     ```bash
     go test -bench=. -benchmem -cpu=1,4,8 ./...
     ```
     * **底层原理**：重点看 `ns/op`（单次开销）与 **`allocs/op`（堆内存分配次数）**。高并发下堆分配越频繁，Go 垃圾回收（GC）的标记清扫压力越大，直接体现为服务端的 **P99 延迟毛刺**；配合 `b.RunParallel` 可暴露多核下的锁竞争（Mutex Contention）。
  2. **第二层：端到端网络极限压测（测真实吞吐与过载保护）**：
     * HTTP 用 `wrk` / `oha`，gRPC 用 `ghz`。
     * 重点关注 **QPS**、**P99 尾延迟**，以及故意用超大并发打爆阈值时，框架 `ratelimit` 是否能精准返回 `429` 保证进程不发生 OOM、且流量回落后瞬间恢复。
  3. **第三层：`pprof` 火焰图瓶颈定位**：
     ```bash
     go tool pprof -http=:6060 http://127.0.0.1:9090/debug/pprof/profile?seconds=30
     ```
     * 结合 `/debug/pprof/heap` 与 `/debug/pprof/goroutine` 精确定位 CPU 热点、内存泄漏与协程阻塞。

---

### Q4：Prometheus + Grafana 监控应该放框架层还是留给业务服务？

* **开发注意事项**：**必须在框架层统一内置技术监控标准，业务服务 0 代码享受基础监控，仅按需打点纯业务指标**。
* **背后的三大底层原理**：
  1. **RED 黄金指标统一化**：框架在 `middleware/metrics` 统一采集 Rate（请求量）、Errors（错误率）、Duration（耗时直方图）与 In-Flight（在途并发），统一标签为 `(kind, operation, code, reason)`，确保**同一套 Grafana 大盘可直接监控所有微服务**。
  2. **Prometheus TSDB 倒排索引与“高基数爆炸（Cardinality Explosion）”原理**：
     * Prometheus 时序数据库为**每一个唯一的标签组合**在内存中建立一条独立 Time Series 并维护倒排索引。
     * 若业务开发不小心把带真实 ID 的路径（如 `/users/1001`、`/users/1002`）作为 `operation` 标签，百万用户会产生百万条时间序列，直接撑爆 Prometheus 内存。由**框架路由层**强制提取路由模板（`GET /users/{id}`）上报，从根源消灭高基数事故。
  3. **OTel API 与 SDK 分离**：微内核只引入极轻量的 `go.opentelemetry.io/otel` 纯接口层（未注入 Provider 时默认走零分配 No-Op）；Exporter 与 Go Runtime 指标隔离在 `contrib/metrics/prometheus`。

---

### 生产环境 9 大暗坑与防御原理解析（架构自审精华）

1. **公网业务端口与内网运维端口（`transport/ops :9090`）物理隔离**
   * **注意事项**：严禁把 `/metrics`、`/debug/pprof/*` 直接挂在对外暴露的 `:8000` 业务端口。
   * **底层原理**：公网暴露 `/metrics` 会泄漏全量内部路由拓扑与业务吞吐指标；暴露 `/debug/pprof/profile?seconds=30` 更可被恶意请求直接制造 CPU 100% 拒绝服务攻击（DoS）。独立内网运维端口可由网关与防火墙做物理隔离。
2. **K8s 滚动发布 `502` 竞态原理与 `DrainTimeout` 优雅摘流 + gRPC 防死锁停机**
   * **注意事项**：收到 `SIGTERM` 信号时，**绝不能立刻关闭监听端口**；gRPC 停机**绝不能裸调 `GracefulStop()`**。
   * **底层原理**：
     * K8s 发送 `SIGTERM` 给 Pod 的同时，异步通知 Endpoints / kube-proxy / Etcd Watch 更新路由表，这一传播通常有 **1~3 秒延迟**。若进程立刻 `Close()` 端口，上游仍在飞的请求直接撞上 `Connection Refused` 变成 `502`。正确时序：**先置 `/readyz` 为 `503` 并从注册中心摘除 → 保持接单等待 `DrainTimeout` 摘流窗口结束 → 再停 Server**。
     * 原生 `grpc.Server.GracefulStop()` **不支持 `context` 超时**，一旦有一个客户端长连接或 Stream 卡住不放，进程会永久僵死无法退出。必须用 `select` 监听 `ctx.Done()`，超时后自动降级调用强制 `Stop()`。
3. **Go 1.22+ 泛型 `Handle[Req, Resp]` 统一双协议方法签名**
   * **注意事项**：HTTP 业务方法应保持 `func(ctx, *Req) (*Resp, error)` 签名，与 gRPC Unary 一致。
   * **底层原理**：若写成原生 `http.HandlerFunc(w, r)`，通用中间件拿不到反序列化后的强类型 `req` 和业务返回的 `error`，`validate` 与统一错误码就会失效。泛型桥接把 HTTP 编解码剥离在传输壳边缘，让内部中间件链 100% 协议无关。
4. **嵌套事务（`tx.InTx` 套 `tx.InTx`）引发数据库连接池永久死锁**
   * **注意事项**：`contrib/orm/gorm` 的 `InTx(ctx, fn)` 必须检测并复用 `ctx` 中已存在的活跃事务连接。
   * **底层原理**：假设连接池上限 `MaxOpenConns = 50`，若 50 个并发请求进入外层 `InTx` 各持 1 个连接不放，且内层 `InTx` 盲目再向根 `*gorm.DB` 申请第 2 个连接——所有 50 个协程互相循环等待连接释放，**整个服务瞬间永久死锁**。
5. **弱网客户端取消（`499`）误触发熔断器雪崩**
   * **注意事项**：熔断器采样只统计 `errors.IsServerFault(err) == true`（`5xx`）的错误。
   * **底层原理**：手机端锁屏或用户关闭页面触发 `context.Canceled`（`499 ClientClosed`）属于客户端行为，服务端本身完全健康；若计入失败率，少数弱网用户就能把后端正常集群误熔断，引发雪崩。
6. **热配置并发读写撕裂（Data Race）与无锁原子切换 + 密钥脱敏**
   * **注意事项**：热更新配置必须使用 `sync/atomic.Pointer[T]`；密码/密钥字段必须使用 `config.Secret` 类型。
   * **底层原理**：Go 中多字节结构体与字符串赋值不是原子操作，边写边读会导致内存撕裂崩溃；采用 Copy-on-Write 构造新配置副本再原子切换指针，请求路径零锁竞争。`Secret` 实现 `slog.LogValuer` 与 `fmt.Stringer` 固定返回 `***REDACTED***`，防止日志落盘泄密。
7. **洋葱中间件链“注册期预编译”消除闭包堆分配（逃逸分析原理）**
   * **注意事项**：中间件链必须在服务启动/路由注册期一次性拼装完成，**严禁在每次请求进来时动态执行 `Chain(mws...)(handler)`**。
   * **底层原理**：Go 编译器进行逃逸分析时，`func(next Handler) Handler` 返回的闭包会捕获外部 `next` 变量并逃逸到堆上。若 10 层中间件在每次请求时现场拼接，单次请求平白多出约 10 次堆分配；注册期静态预编译可把请求期链式调用开销压至 **`0 allocs/op`**。

---

## 第二章：Go 语言底层机制与框架编码通用注意事项

> 这些底层规律贯穿整个 `prag-frame` 的每一关，写代码前先在脑中过一遍，能直接避开 80% 的隐蔽 Bug。

### 1. Go `interface` 双字结构与“类型化 `nil`（Typed Nil）”大坑
* **底层原理**：Go 的 `error` 接口底层是一个双字结构体 `iface{tab *itab, data unsafe.Pointer}`，分别存储**动态类型**与**动态值**。只有当**类型和值都为 `nil`** 时，`err == nil` 才成立。
* **实战坑点**：若将 `var nilErr *Error = nil` 传给 `target error`，此时接口的值是 `(*Error)(nil)`，因此 `target != nil`！在实现 `Is(target error) bool` 时，做类型断言 `t, ok := target.(*Error)` 后**必须同时校验 `e != nil && t != nil`**，否则就会触发空指针解引用 Panic。

### 2. Go `map` 的引用本质、`runtime.throw` 致命崩溃与不可变铁律
* **底层原理**：Go 的 `map` 变量本质上只是一个指向 `*runtime.hmap` 的指针；并且 Go 运行时对并发写同一张 `map` 触发的 `fatal error: concurrent map writes` **使用的是 `runtime.throw` 而非 `panic`——这意味着连 `recovery` 中间件的 `recover()` 都救不了，整个进程直接暴毙退出！**
* **开发注意事项**：
  1. **不可变（Clone-on-Write）铁律**：包级全局错误常量（如 `ErrUserNotFound`）以及挂载在 `context.Context` 中的 `Metadata`，任何修改操作（`WithExtension`、`AppendToClientContext`）都**必须先通过 `maps.Clone` / `md.Clone()` 深拷贝后再写**。
  2. **零值 `nil` 延迟分配**：结构体中不常用的 `map` 字段初始化时保持 `nil`（如 `NewError` 中不写 `map[string]string{}`），能省掉一次 `runtime.makemap` 堆分配，并配合 `json:",omitempty"` 干净省略空字段。

### 3. Go `slice`（24 字节切片头）共享底层数组陷阱
* **底层原理**：Go 切片是一个 24 字节的描述符 `{Data uintptr, Len int, Cap int}`。直接返回内部切片或浅拷贝切片，调用方修改下标元素甚至 `append`（在 `Cap` 足够时）会直接覆盖原结构体的底层数组！
* **开发注意事项**：对外暴露内部切片（如 `Metadata.Values(key)`）或做深拷贝（`Metadata.Clone()`）时，一律使用标准库 `slices.Clone` 隔离底层数组。

### 4. `context.WithValue` 必须使用“私有空结构体”做 Key
* **开发注意事项**：定义 `ctxKey` 时永远写 `type serverMetadataKey struct{}`，传入 `serverMetadataKey{}`，**禁止使用 `string` 常量做 Key**。
* **背后的两大底层原理**：
  1. **编译/类型系统级隔离**：不同包定义的未导出 `struct{}` 类型绝不相等，100% 杜绝第三方库与框架的 Key 字符串碰撞覆盖。
  2. **零内存分配**：`unsafe.Sizeof(struct{}{}) == 0`，所有空结构体指针在 Go 运行时都指向全局唯一的 `runtime.zerobase` 地址，不产生任何堆内存分配。

### 5. 标准库 `errors.Is` / `errors.As` 的洋葱剥离循环原理
* **底层原理**：`stderrors.Is(err, target)` 内部是一个递归循环：先判断 `err == target` → 再检查 `err` 是否实现 `Is(error) bool` → 最后调用 `Unwrap() error` 剥下一层继续。
* **开发注意事项**：自定义错误链容器时，必须同时实现 `Unwrap() error`（保住底层因果链）和精确的 `Is(error) bool`（按业务错误码 `Code + Reason` 匹配，不被文案微调影响）。

### 6. Go 框架测试代码设计的 7 大通用心法
1. **表驱动测试（Table-Driven Tests）**：把多组输入/预期/子用例名称放进 `[]struct{}`，配合 `t.Run` 隔离执行，增删用例零重复样板代码。
2. **防自环短路假阳性**：测试跨协议编解码（如 `TestGRPCRoundTrip`）时，必须手动切断原对象内存引用（传 `status.FromError(orig).Err()` 而非 `orig`），防止被 `errors.As` 短路命中导致“看似绿灯、实际编解码一行没测到”。
3. **破坏式不可变验证**：测深拷贝/克隆时，故意在调用前或返回后篡改切片元素（如 `"tampered"`），反向证明内部底层数组绝无共享别名。
4. **测试桩自身必须并发安全**：异步后台协程写缓冲时，测试里绝不能传裸 `bytes.Buffer`（否则 `-race` 报错的是测试桩本身），应包装带 `sync.Mutex` 的 `safeBuffer`。
5. **用双通道确定性同步替代脆弱的 `time.Sleep`**：测试慢消费者/队列满背压时，设计 `started` + `release` 两个 channel 精确卡住后台协程，既快如闪电又永不出现 CI 偶发超时（Flaky Test）。
6. **`t.TempDir()` 与 `t.Cleanup()` 零环境污染**：文件 I/O 测试统一写 `t.TempDir()`（测试结束自动回收）；修改包级全局状态（如 `SetDefault`）时第一时间注册 `t.Cleanup` 还原现场。
7. **`b.ReportAllocs()` + 预热稳态基准**：测试带 `sync.Pool` 的热路径时，在进入 `b.Loop()` 前先预热 1 次，测得才是真实的稳态 `allocs/op`。

---

## 第三章：第 1 关（`errors` + 环境基线）实战问答与 Code Review 复盘

> 对应文件：[errors.go](../errors/errors.go)、[codes.go](../errors/codes.go)、[types.go](../errors/types.go)、[errors_test.go](../errors/errors_test.go)

### Q5：`go get` 报错 `verifying module: invalid GOSUMDB: malformed verifier id`
* **根因**：`go env` 全局配置误将旧公司私有域名填入 `GOSUMDB`。`GOSUMDB` 仅用于校验公网开源包防篡改签名（需要公钥或官方域名）；私有库应配在 `GOPRIVATE` 中跳过校验。
* **解决**：`go env -u GOPRIVATE` 清理旧私有配置 + `go env -w GOSUMDB=sum.golang.google.cn` 设为国内官方校验镜像；注意本地终端 `PATH` 中的 Go 版本（`1.19.5`）需与 GoLand SDK（`1.27.3`）保持一致。

### Q6：私有字段 `cause error` 的作用是什么？
* **物理防泄密**（小写字段不被 `json.Marshal` 暴露给前端） + **对内全透明排障**（`Error()` 输出完整根因） + **打通 `Unwrap()` 错误链**。

### Q7：gRPC 隐式接口 `GRPCStatus() *status.Status` 如何实现双协议无损往返？
* **原理**：Go gRPC 的 `status.FromError` 内部自动断言 `interface{ GRPCStatus() *status.Status }`（Duck Typing）。用 Google 官方标准载体 `&errdetails.ErrorInfo{Reason, Metadata}` 把业务原因与扩展信息塞入 gRPC `Details`，对端遍历 `gs.Details()` 即可无损还原。

### Q8：`types.go` 文件的职责边界是什么？
* **架构守门**：消除魔法数字，防止 `internal/biz` 违规 `import "net/http"`；提供 11 组常用状态码构造/判断器与熔断器专用的 `IsServerFault(err)`。

### Q9（重点复盘）：为什么 `FromError` 必须把 `errors.As` 放在 `status.FromError` 之前？
* **原因**：正因为我们自己的 `*Error` 实现了 `GRPCStatus()`，若 `status.FromError` 排在前面，本进程内的 `*Error` 也会被误认成 gRPC 错误拉去走一遍 Protobuf 打包再拆包，导致：① **私有 `cause` 被洗丢**；② **非标 HTTP 码（如 `422`）被失真篡改为 `500`**；③ **性能白白劣化 300+ 倍**（`744 ns / 31 allocs` vs `~2 ns / 0 allocs`）。

### Q10（重点复盘）：三方库 / gRPC 错误本身没有 `cause` 字段，为什么转换时还要调用 `.WithCause(err)`？
* **视角转换**：不是去读三方错误里有没有 `cause` 字段，而是**把外部传入的整个三方错误对象本身作为起因，存入我们 `Error.cause` 这个内胆槽位**。不加它就会把活的 `error` 对象退化成死字符串，剪断 Go 标准库 `Unwrap()` 链条，导致上层 `errors.Is(ret, io.EOF)` 或 `errors.As(ret, &mysqlErr)` 失效。

### Q11：第 1 关 Code Review 其他核心边界检查清单
1. **`FromError(nil)` 必须首行返回 `nil`**：因为 `status.FromError(nil)` 会返回 `(OK, true)`，不拦截会误造 `200` 错误对象。
2. **`FromGRPCCode` 必须覆盖全部 17 个 gRPC 状态码**：初版遗漏了 `codes.Unauthenticated -> 401`，已补齐并抽离常量 `StatusClientClosed = 499`。
3. **第 1 关实测基准**：`BenchmarkNewError-18` 达到 **`1.572 ns/op | 0 B/op | 0 allocs/op`**；全量单测 `-race` 覆盖率 **88.0%**。

### 第 1 关测试代码编写思路（[errors_test.go](../errors/errors_test.go)）
* **`TestErrorImmutabilityAndConcurrency`**：模拟全局哨兵常量 `ErrUserNotFound`，开 64 个协程并发调用 `WithCause` / `WithExtension` / `WithExtensions` 并做 `json.Marshal`，跑完反向断言原哨兵 `Unwrap() == nil` 且 `len(Extensions) == 0`。
* **`TestErrorChainAndIs`**：覆盖“同 `Code+Reason` 不同 `Message` 仍匹配”、`Unwrap` 穿透至 `sql.ErrNoRows`、`fmt.Errorf("%w")` 多层包装，以及全方法 `nil` / Typed-Nil 安全。
* **`TestGRPCRoundTrip`**：表驱动覆盖全部 11 种 HTTP 状态码；**刻意传 `status.FromError(orig).Err()` 切断原指针**，真正走完 `GRPCStatus()` 编码 + `ErrorInfo` 解码全链路。
* **`TestJSONSerializationSafety`**：**正负双向断言**——负向断言 JSON 中不包含内网 IP `"10.0.8.25"`、`"cause"` 或空 `"extensions"`；正向断言服务端内部 `err.Error()` 仍保留 `"10.0.8.25:3306"` 供排障。
* **`TestFromErrorAndServerFault`**：重点验证 `FromError(nil) == nil`（规避 `status.FromError(nil) == OK`），并用 `%w` 包装 `context.Canceled`（断言 `499` 且非服务端故障）和 `context.DeadlineExceeded`（断言 `504` 且是服务端故障）。
* **`TestSemanticHelpers`**：表驱动校验全部 11 组 `Xxx` / `Xxxf` / `IsXxx`（含传 `nil` 必返回 `false`）。
* **基准测试**：`BenchmarkNewError` 验证延迟初始化 `Extensions` 达成 **`0 allocs/op`**；`BenchmarkGRPCRoundTrip` 量化跨线编解码成本以支撑 `errors.As` 优先直通决策。

---

## 第四章：第 2 关（`metadata/` 与 `transport/`）开发注意事项与设计原理解析

> 本章完整记录第 2 关的设计注意事项、协议/并发原理、问答与 Code Review 实测复盘。

### 注意事项 1：为什么入站 `ServerContext` 与出站 `ClientContext` 必须用两套 Key 物理隔离？
* **安全工程原理（Confused Deputy Problem / 糊涂代理人问题）**：
  * 上游请求带进来的 Header 中包含敏感鉴权信息（如 `Authorization`、`Cookie`）甚至外部伪造的内部字段（如 `X-Internal-Admin: true`）。
  * 若入站与出站共用同一个 `ctxKey`，本服务在调下游微服务或第三方网关时，会把用户 Token 与伪造 Header 原封不动透传出去，造成**凭证泄漏或越权穿透**。
  * **铁律**：`ServerContext`（只读入站）与 `ClientContext`（显式出站）物理隔离，只有中间件按白名单显式拷贝的字段（如 `x-trace-id`、`x-tenant-id`）才能进入出站流。

### 注意事项 2：为什么 `Metadata` 所有 Key 必须第一时间 `strings.ToLower(key)`？
* **网络协议底层差异**：
  * **HTTP/1.1（RFC 7230）** Header 大小写不敏感，Go `net/http` 会默认转为驼峰首字母大写格式（`CanonicalMIMEHeaderKey`，如 `X-Trace-Id`）。
  * **HTTP/2 & gRPC（RFC 7540）** 强制要求所有 Header Key **必须全小写**（`x-trace-id`），发送大写 Header 会被 gRPC 协议栈直接拒绝。
  * **铁律**：在 `Metadata` 入口（`New`/`Pairs`/`Get`/`Values`/`Set`/`Add`/`Delete`）统一 `strings.ToLower`，彻底抹平双协议差异。

### 注意事项 3：微服务扇出并发调用（Fan-out）下 `AppendToClientContext` 的并发安全红线
* **场景**：一个接口用 `errgroup` 同时并发调用用户服务、订单服务、积分服务，三路协程共享同一个父 `ctx`，各自调用 `metadata.AppendToClientContext(ctx, "x-target", ...)`。
* **铁律**：如果父 `ctx` 里原本已经存在 `ClientMetadata`，**必须先调用 `md.Clone()` 生成全新副本再追加写入**，绝对不能直接修改从父 `ctx` 取出的原 `Metadata` map（否则直接触发第二章第 2 条所述的 `runtime.throw` 进程级崩溃）。

### 注意事项 4：`Pairs(kv ...string)` 奇数入参防御原则
* **注意事项**：框架基础工具函数绝不能因为调用方少传一个参数（如 `Pairs("k1", "v1", "k2")`）导致 `kv[i+1]` 下标越界 Panic。循环步进 `i += 2` 时必须判断 `i+1 < len(kv)`（或按 `len(kv) - len(kv)%2` 截断处理），确保零越界风险。

### 注意事项 5：Go 接口隔离原则（ISP）与零拷贝适配在 `transport` 中的落地
1. **为什么拆开 `Server` 与可选 `Endpointer`？**
   * 未来接入 Kafka 消费者、Cron 定时任务等后台工作负载时，它们需要统一受 `App` 生命周期 `Start`/`Stop` 调度（实现 `Server`），但它们**没有对外监听端口，也不需要注册到 Etcd**。拆出可选的 `Endpointer` 接口，避免强制所有工作负载实现无意义的 `Endpoint()` 方法。
2. **为什么 `Transporter` 定义 `Header` 接口而不是直接返回 `metadata.Metadata`？**
   * 一次 HTTP 请求可能携带几十个 Header（`User-Agent`、`Accept`、`Cookie` 等），但框架中间件实际只会读取其中 2~3 个。
   * 定义抽象的 `Header` 接口，就能让 HTTP 层**零拷贝直接包装原生 `http.Header`**，按需读取，省掉每次请求把所有 Header 全量拷贝成新 `Metadata` map 的内存与 CPU 开销。

### 第 2 关编码问答与深度原理解析（Q12 ~ Q18）

> 对应文件：[metadata.go](../metadata/metadata.go)、[metadata_test.go](../metadata/metadata_test.go)、[transport.go](../transport/transport.go)、[transport_test.go](../transport/transport_test.go)

#### Q12：`Pairs(kv ...string)` / `New(...)` 中同一个 Key 传多个值怎么处理？为什么用 `Add` 而不是 `Set`？
* **做法**：调用方重复传同一个 Key 多次（如 `Pairs("X-Tag", "vip", "x-tag", "gray")`），循环内部统一调 **`md.Add(kv[i], kv[i+1])`**。
* **原理**：
  1. `...string` 扁平参数无法直接传切片，重复 Key 是传入多值的唯一标准语法（与官方 `grpc/metadata.Pairs` 一致）。
  2. 在 `New(mds...)` 合并多个 map 时，若不同 map 存在 `"X-Tag"` 和 `"x-tag"`，转小写后会产生键名冲突；Go 的 `map` 遍历顺序是**随机的**，若用 `Set` 会随机丢掉其中一个值，只有用 `Add` 才能保证全部保留。

#### Q13：`Range(f func(k string, v []string) bool)` 是拿来做什么的？没有返回值，使用方怎么知道提前退出？
* **两大用途**：① 客户端发包前遍历全部出站元数据写进 HTTP/gRPC Header；② 中间件扫描违规字段并实现“找到即停”。
* **原理**：`return false` **不是 `Range` 汇报给调用方，而是调用方给 `Range` 下达的 `break` 急刹车指令**（`return true` 等价于 `continue`）。调用方自己写的闭包 `f` 可以直接把命中结果赋值给外层局部变量带出。
* **现代 Go 彩蛋**：`func(func(K, V) bool)` 恰好匹配 Go 1.23+ 原生迭代器 `iter.Seq2[K, V]`，在 Go 1.27 下可直接写 `for k, v := range md.Range { break }`。

#### Q14：既然 `Set` / `Add` 也是导出方法，如何真正防止下游通过 `ctx` 篡改共享 `Metadata`？
* **演进方案（读写接口分离）**：
  * **构建期**：`New` / `Pairs` 返回具体可写类型 `Metadata`，允许自由 `Set`/`Add`。
  * **消费期**：`FromServerContext` / `FromClientContext` 返回只读接口 **`Reader`**（仅含 `Get`、`Values`、`Range`、`Clone`）。
  * **原理**：在编译期直接从方法集里物理移除 `Set`/`Add`/`Delete`，GoLand 连自动补全都不显示；若确实要改，编译器强制调用方先 `md.Clone()` 出全新副本再改——**0 额外内存分配，安全性超越官方 `grpc/metadata`（仅靠注释约束）**。

#### Q15：每次请求不是都会新建专属的 `md` 吗？为什么还会有并发读写 `map` 问题？
* **根本原因**：同一次请求在生命周期内往往会**分裂出多个子协程，共享同一个 `ctx`（指向同一份 `md`）**：
  1. 聚合接口用 `errgroup` **并发扇出调用**多个下游 RPC，各协程同时调 `AppendToClientContext`；
  2. 主流程返回退栈跑出站中间件读 `md` 的同时，后台起异步协程（如审计日志）也在读 `md`。
* **原理**：Go 的 `map` 在**多协程同时只读**时 100% 线程安全且无锁；但只要出现 **1 读 + 1 写** 就立刻触发 `runtime.throw` 进程级崩溃。因此：**入站读只读视图 `Reader`，扇出追加 `AppendToClientContext` 必须先 `Clone()`**。

#### Q16：`NewServerContext(ctx, md)` 到底需不需要 `md.Clone()`？（所有权移交 vs 写时复制）
* **结论**：**不需要 `Clone`**（零拷贝所有权移交），与 `NewClientContext` 保持一致！
* **原理**：
  * `NewServerContext` / `NewClientContext` 发生在**并发分叉前的单协程入口**，调用方组装完 `md` 塞进 `ctx` 后即**移交所有权（Ownership Transfer）**，后续不再修改原变量。若此处再 `Clone` 一次，每笔请求白白多一次全量 map+切片堆分配。
  * 而 `AppendToClientContext` 发生在**并发分叉后的中途派生**，必须先 `oldMd.Clone()`（写时复制 / Copy-on-Write）保护父 `ctx`。

#### Q17：为什么会设计出站 `ClientContext`？请求不是进入我们的服务吗？
* **微服务双角色模型**：在微服务架构中，服务 A 收到网关请求时扮演 **Server**（读 `ServerContext`）；当它内部再去调下游服务 B 的 RPC/HTTP 时，它同时扮演了 **Client**（写 `ClientContext`）。
* **三条通道边界区分**：
  * **收上游**：`metadata.ServerContext`
  * **给上游回包响应头**：`transport.Transporter.ResponseHeader()`
  * **调下游带出去的请求头**：`metadata.ClientContext`（物理隔离防上游 `Authorization`/`Cookie` 意外外泄）

#### Q18：`KindOps` 是什么？Go 参数类型简写陷阱与官方英文 GoDoc 规范
1. **`KindOps = "ops"`**：专指内网运维端口（`:9090`，承载 `/healthz`、`/readyz`、`/metrics`、`pprof`），实现公网隔离、防探针刷屏日志/追踪、防误注册服务发现。
2. **Go 参数类型简写陷阱**：`func Foo(ctx, md Metadata)` 会让编译器把 `ctx` 也当成 `Metadata` 类型；不同类型参数必须显式写出 `ctx context.Context, md Metadata`。
3. **Go 官方英文 GoDoc 三大黄金规范**：
   * **包注释**：必须以 `// Package <pkgname> <verb>...` 开头（紧贴 `package` 行无空行）。
   * **导出符号注释**：必须以**精确的符号名 + 第三人称单数动词**开头（如 `// NewServerContext returns...`、`// Reader provides...`），`pkg.go.dev` 和 IDE 会直接抽取展示。
   * **契约显式化**：涉及所有权转移或边界条件（如“调用后不得再修改 `md`”、“奇数参数忽略末尾孤立 key”）必须在 GoDoc 中写明。

#### Q19：64 协程扇出并发压测与 `go test -race` 并发竞态检测的底层原理是什么？
* **测试设计（制造冲突高压锅）**：在 `TestConcurrentFanOut` 中构造同一个携带入/出站元数据的父 `parent` Context，启动 64 个 goroutine 并发读取 `FromServerContext(parent)` 并同时基于 `parent` 调用 `AppendToClientContext`。若内部未做 `Clone()` 隔离，并发读写会立刻撞上同一张底层 `map`。
* **底层原理（ThreadSanitizer / TSan）**：
  1. **编译期指令插桩 + 影子内存（Shadow Memory）**：开启 `-race` 后，Go 编译器在每次内存读写前后插入监控指令，并用 4~8 倍大小的影子内存账本记录每次访问的协程 ID 与逻辑时钟。
  2. **Happens-Before 静态同步关系判定**：即使多协程在运行时碰巧错开未实际崩溃，只要 TSan 检测到“两个协程对同一地址存在无同步锁/通道的读写交集”，就会立即判定 `WARNING: DATA RACE` 并打印精确的读写行号与协程创建栈。
* **工程铁律**：由于 `-race` 会带来 **5~10 倍内存开销与 2~10 倍 CPU 减速**，**单测与 CI 必须强制开启 `go test -race ./...`，生产环境 `go build` 严禁开启**。

---

### 第 2 关 Code Review 复盘与实测记录

1. **Review 发现并优化的 5 处细节**：
   * **`Clone()` 消除双重哈希开销**：原代码先 `maps.Clone(m)` 再 `for` 循环逐个覆写 `slices.Clone(v)`，等于整张 map 白白哈希复制了两遍；改为 `make(Metadata, len(m))` 单次遍历完成深拷贝，并移除多余的 `"maps"` 导入。
   * **`Add()` 消除双重 map 查找与空入参幽灵 Key**：原代码先 `if _, ok := m[key1]; !ok { make(...) }` 再 `append`；Go 原生 `append(nil, value...)` 本身就会精确按需分配一次切片，直接 `m[k] = append(m[k], value...)` 少一次哈希查找；同时首行拦截 `len(value) == 0`，防止空调用写入幽灵空切片键。
   * **`Set()` 与 `Delete()` 精简**：`Set` 拦截 `len(value) == 0` 防空写；`Delete` 直接 `delete(m, strings.ToLower(key))`，去掉多余的 `if _, ok := m[k]` 预查。
   * **`New(mds...)` 精确预分配容量**：预统计所有入参 map 的总 key 数 `total`，一次性 `make(Metadata, total)` 合并，并消除了 `len(mds) == 0` 时连续分配两次空 map 的浪费。
   * **`NewServerContext` 统一为零拷贝所有权移交**：去掉冗余 `md.Clone()`，并在 GoDoc 中明确所有权契约。
2. **第 2 关实测基准与覆盖率（Go 1.27.3 `-race`）**：
   * `metadata`：单测覆盖率 **97.1%**（64 协程扇出并发压测零竞态）；`BenchmarkMetadataGet` **`10.37 ns/op | 0 B/op | 0 allocs/op`**，`BenchmarkServerContextRoundTrip` **`20.71 ns/op | 48 B/op | 1 allocs/op`**，`BenchmarkAppendToClientContext` **`126.3 ns/op | 480 B/op | 5 allocs/op`**。
   * `transport`：单测覆盖率 **93.3%**；`BenchmarkTransportContextRoundTrip` **`12.74 ns/op | 48 B/op | 1 allocs/op`**。

### 第 2 关测试代码编写思路（[metadata_test.go](../metadata/metadata_test.go) & [transport_test.go](../transport/transport_test.go)）
* **`metadata_test.go`**：
  * `TestNewAndPairs`：刻意制造跨 map 大小写冲突键（`"X-Tag"` 与 `"x-tag"`）验证合并保留；因 Go 原生 map 遍历顺序随机，断言允许 `["a","b"]` 或 `["b","a"]` 防止假失败；同时测 `Pairs` 奇数孤立参数安全忽略。
  * `TestMetadataCRUDAndImmutability`：破坏式篡改 `Values` 返回切片、调用 `Set` 后原地修改输入切片、修改 `Clone` 结果，三重证明零底层数组别名；并测空 `Add`/`Set` 无副作用及 `nil` 接收者安全。
  * `TestRange`：验证回调返回 `false` 提前退出（类似 `break`）、回调内改切片不影响原数据、兼容 Go 1.23+ `for range md.Range` 原生语法，以及 `nil` 安全。
  * `TestContextIsolationAndNilSafety`：验证入站 `Authorization` 绝不泄漏到出站 `ClientContext`；同时断言 **`ok == false && r == nil`**，拦截 Typed-Nil `Reader` 逃逸。
  * `TestConcurrentFanOut`：64 协程共享同一个父 `ctx`（模拟 `errgroup` 扇出），一边并发读入站 `ServerContext`、一边并发调 `AppendToClientContext`，跑 `-race` 零告警并断言父 `ctx` 未被污染。
* **`transport_test.go`（纯契约包测试范式）**：
  * 不引入任何 `net/http` 或 `grpc` 依赖，定义最小内存 Mock（`mockHeader`、`mockTransporter`、`mockServer`）即可完整验证 `Kind.String()`、入/出站 Context 隔离、`nil` 安全与可选 `Endpointer` 接口隔离原则（ISP）。

---

## 第五章：第 3 关（`log/` 上下文日志内核）注意事项、问答与复盘（Q20 ~ Q36）

> 对应文件：[logger.go](../log/logger.go)、[config.go](../log/config.go)、[context.go](../log/context.go)、[async.go](../log/async.go)、[secret.go](../log/secret.go)、[log_test.go](../log/log_test.go)

### 第一部分：导师重点强调的开发注意事项与暗坑防线（注意事项 1 ~ 9）

#### 注意事项 1：二次封装日志库必修正 `skip = 3`，且所有对外入口必须“一跳直达”
* **暗坑**：若在封装的 `Info` 里直接调 `l.slogger.Info`，开启 `AddSource: true` 后全服务日志行号全都会歪到 `logger.go`；若包级 `log.Info` 再去调 `Default().Info`，栈帧又会多 1 层！
* **铁律**：必须手写 `runtime.Callers(3, pcs[:])` + `slog.NewRecord(..., pcs[0])`，且全部 16 个对外方法（实例 + 包级、`Debug/Info/Warn/Error` + `*f`）均直接调用 `log(ctx, 3, ...)` / `logf(ctx, 3, ...)`，严禁嵌套转发。

#### 注意事项 2：`contextHandler.WithAttrs` / `WithGroup` 绝不能把装饰器外壳弄丢
* **暗坑**：若写成 `return h.inner.WithAttrs(attrs)`，调完 `logger.With("module", "pay")` 拿到的新 Logger 只剩原生 JSONHandler，`ctx` 里的 `trace_id` 再也提取不出来了。
* **铁律**：必须重新包裹 `&contextHandler{inner: ..., extractors: h.extractors}` 返回；同时遇 `len(attrs) == 0` / `len(name) == 0` 时直接返回 `h`，省去无意义分配。

#### 注意事项 3：`ContextWithAttrs` 严禁直接 `append(oldAttrs, attrs...)`
* **暗坑**：当父 `ctx` 中 `oldAttrs` 的底层数组还有剩余 `cap` 时，两个子协程并发 `append` 会同时往父切片同一个下标硬写，触发 Data Race 互相覆盖。
* **铁律**：必须使用 **`slices.Concat(oldAttrs, attrs)`** 分配全新独立底层数组（写时复制）。

#### 注意事项 4：`AsyncWriter.Write(p)` 必须拷贝脱离 `p` + `sync.Pool` 闭环防泄漏
* **暗坑**：`slog.JSONHandler` 用 `sync.Pool` 复用字节数组，`Write(p)` 一返回底层内存下一纳秒就会被别的协程覆写，直接把 `p` 塞进 `ch` 会导致 JSON 乱码错位且 `-race` 报错。
* **铁律**：入队前必须从 `bufPool` 借出并拷贝；**队列满走 `default` 丢弃分支时必须当场归还 `recycleBuf(bufPtr)`**；回收时必须检查 **`cap(*bufPtr) <= maxPooledBufCap (16KB)`**，防止偶发超大日志永久钉死池内存。

#### 注意事项 5：`AsyncWriter` 并发 `Write` 与 `Close` 必须用 `RWMutex` + 幂等判断护航
* **暗坑**：停机调 `close(a.ch)` 的同一微秒若有协程仍在执行 `a.ch <- bufPtr`，会触发不可恢复的 `panic: send on closed channel`；二次调用 `Close()` 重复 `close(a.ch)` 会触发 `panic: close of closed channel`。
* **铁律**：`Write` 持读锁 `RLock`（多核并行零互斥），`Close` 持写锁 `Lock` 并检查 `if !a.closed` 才关闭 `ch`，随后通过 `<-a.done` 等待后台协程完成最终 `bw.Flush()` 才返回。

#### 注意事项 6：异步定时兜底 + 严格逆序关闭（绝不关 `Stdout`/`Stderr`）
* **暗坑**：只靠 `32KB` 缓冲满才刷盘会导致低峰期日志长时间卡在内存里；关闭时若先关 `logFile` 再关 `AsyncWriter`，最后 32KB 遗言日志会写入已关闭句柄而全部丢失！
* **铁律**：后台 `loop()` 必须配定时 `Ticker`（默认 `100ms`）兜底刷盘；`cleanup` 用 `sync.OnceValue` 封装幂等，且**严格先 `aw.Close()` 排空刷盘，再 `logFile.Close()` 关文件**，同时绝不关闭 `os.Stdout` / `os.Stderr`。

#### 注意事项 7：`Debugf` / `Infof` 必须在 `fmt.Sprintf` 之前先检查 `Enabled`
* **暗坑**：Go 是先计算函数实参再进入函数体；若写成 `l.log(ctx, 3, slog.LevelDebug, fmt.Sprintf(...))`，即使线上 `INFO` 级别关闭了 `DEBUG`，仍会白跑一遍昂贵的 `fmt.Sprintf` 并产生堆分配。
* **铁律**：单独实现私有 `logf`，先过 `if !l.slogger.Enabled(ctx, level) { return }` 阀门，再执行 `fmt.Sprintf`。

#### 注意事项 8：并发全局状态、`Config` 平铺标签与基础边界防呆
1. 全局 `defaultLogger` 必须使用 **`atomic.Pointer[Logger]`** 无锁读写，严禁裸全局变量。
2. `Config` 中显式平铺 `ServiceName` / `ServiceVersion` / `Env`（规避 `encoding/json` 自动平铺匿名嵌入而 `yaml.v3` 必须加 `,inline` 的跨库差异）。
3. 大写导出的构造函数（如 `NewAsyncWriter`）**绝不能返回小写未导出类型**。
4. `Write(p []byte)` 判空必须写 **`len(p) == 0`**（不要写 `p == nil`），同时拦住 `nil` 与空切片 `[]byte{}`。

#### 注意事项 9：“谁创建谁关闭”所有权与 `slog` 易漏陷阱
1. `With()` 派生的子 Logger 共享父 `AsyncWriter` 和 `*slog.LevelVar`，但 **`closer` 必须留空为 `nil`**，防止子模块 `defer child.Close()` 关瘫全服务日志；`New` 不关闭调用方自行打开并传入的 `*os.File`。
2. `slog.HandlerOptions.Level` 必须传入原子指针 **`*slog.LevelVar`**（传静态 `slog.Level` 值会导致动态热调级别完全失效）。
3. `handler.WithAttrs(staticAttrs)` 返回新 Handler，**必须接住返回值**（`baseHandler = baseHandler.WithAttrs(staticAttrs)`），否则静态服务标签会被静默丢弃。
4. `SetDefault` 同步调用 `slog.SetDefault` 前必须判 `l.slogger != nil`（防官方 `slog.SetDefault(nil)` Panic）。

---

### 第二部分：第 3 关编码问答与底层原理全记录（Q20 ~ Q36）

#### Q20：`(s Secret) LogValue() slog.Value` 如何实现？
* **实现**：仅 1 行 `return slog.StringValue(RedactedValue)`（`RedactedValue = "***REDACTED***"`）。
* **原理**：实现标准库 `slog.LogValuer` 接口后，哪怕把整个含密码的大配置结构体丢进 `slog.Info("cfg", "c", cfg)`，`slog` 在序列化该字段前会自动调用 `LogValue()`，从不读取底层明文字符串。

#### Q21：`GoString()` 是怎么回事？已有 `String()` 为何还要实现它？
* **坑点**：Go 标准库 `fmt` 包对 **`%#v`**（打印 Go 语法结构体字面量）会**无视 `String()` 方法**，直接扒开底层原始字符串输出密码明文！
* **解法**：实现 `fmt.GoStringer` 接口的 `GoString() string { return RedactedValue }`，把 `%#v` 这个后门彻底焊死。

#### Q22：`LogValue` / `String` / `GoString` / `MarshalText` 从未手动调用，究竟何时被触发？
* **本质**：它们全都是 Go 标准库的**隐式钩子接口（Duck Typing）**，业务代码从不手动调用。
  * `fmt.Print*` / `%s` / `%v` / `%+v` 在格式化瞬间断言 `fmt.Stringer`；
  * `fmt.Printf("%#v")` 在格式化瞬间断言 `fmt.GoStringer`；
  * `slog` 在即将落盘写日志前调用 `Value.Resolve()` 断言 `slog.LogValuer`（若级别不够被短路，甚至零触发）；
  * `encoding/json`（及 YAML/XML 库）在序列化瞬间断言 `encoding.TextMarshaler`。
* 与第 1 关的 `Unwrap()` / `GRPCStatus()` 属于同一套 Go 哲学；唯一显式取明文正门是 `.Expose()`，便于全仓库审计。

#### Q23：`ContextWithAttrs(ctx, attrs...)` 如何实现？为何不能直接 `append`？
* **实现**：使用私有空结构体 `contextAttrsKey{}` 存取 `[]slog.Attr`；追加时必须使用 **`slices.Concat(oldAttrs, attrs)`** 分配全新独立底层数组。
* **并发陷阱**：若直接 `append(oldAttrs, attrs...)`，一旦父 `ctx` 里的 `oldAttrs` 还有剩余 `cap`，两个并发子协程会同时往父切片底层数组的同一个下标硬写，触发 Data Race 互相覆盖。
* **热路径优化**：对外 `AttrsFromContext` 返回 `slices.Clone` 副本防外部篡改；同包内 `contextHandler.Handle` 只读直取 `ctx.Value(...)`，省掉一次堆分配。

#### Q24：日志库如何支持本地配置注入（如从 `config.yaml` 加载日志等级等配置）？
* **双轨合一**：同时提供声明式 **`Config` 结构体**（管 YAML/JSON/环境变量注入）和编程式 **`Option` 函数**（管代码级钩子如 `WithWriter`、`WithExtractor`、`WithHandler`）。
* **零依赖技巧**：结构体标签 `` `yaml:"level"` `` 只是纯字符串元数据，无需在 `log` 包引入任何三方 YAML 库，后续第 4 关 `config` 包解析后直接填充即可。
* **启动与热更新联动**：启动前用 `log.Default()` 兜底报错 → 读完配置调 `log.NewWithConfig(cfg.Log)` + `log.SetDefault(l)` 接管全局 → 热更新时调 `l.SetLevelString("debug")` 实时切换。

#### Q25：`context.go` 里的 `ContextWithAttrs`、`ContextExtractor`、`contextHandler` 分别做什么用？
* 以微服务下单排障为例：
  1. **`ContextWithAttrs`（主动贴贴纸）**：中间件/业务层拿到 `user_id`、`order_id` 时贴进 `ctx`，深层 `data` 层报错只管打 `log.Error(ctx, "mysql timeout")`，日志自动补齐业务 ID。
  2. **`ContextExtractor`（零依赖动态掏数据）**：定义 `func(ctx) []slog.Attr` 插座，让未来第 7 关 OTel 追踪能动态掏出实时变化的 `trace_id` / `span_id`，同时保持 `log` 包 0 外部依赖。
  3. **`contextHandler`（幕后自动盖章机）**：原生 `slog.JSONHandler` 默认无视 `ctx`；通过装饰器包在它外层拦截 `Handle(ctx, r)`，把上述两路字段盖章合进 `Record` 后再交由底层落盘。`WithAttrs` / `WithGroup` 必须**重新套回 `&contextHandler{...}` 外壳**，防止派生子 Logger 丢能力。

#### Q26：Go 官方 `log/slog` 包的架构是怎样设计的，每个部分起什么作用？
* 采用编译器式**前后端分离流水线**，共 6 大核心组件：
  1. **`slog.Logger`**（前端门面）：内部仅持有一个 `handler`，负责判级别、抓时间/PC、打包 `Record`。
  2. **`Level` / `LevelVar`**（等级阀门）：`Debug=-4 / Info=0 / Warn=4 / Error=8`（间隔 4 预留扩展槽）；`LevelVar` 基于 `atomic.Int64` 支持无锁热切换。
  3. **`Attr` / `Value`**（高性能键值）：零装箱强类型联合体，避免 `map[string]any` 反射与堆逃逸。
  4. **`Record`**（单条日志信封）：封装 `Time`/`Message`/`Level`/`PC` 与内嵌 `front [5]Attr` 栈数组。
  5. **`slog.Handler`**（后端插件槽）：含 `Enabled`、`Handle`、`WithGroup` 与 **`WithAttrs`（启动期预编译静态字段 JSON 字节，后续打 1 亿条日志直接内存拷贝免序列化）**。
  6. **`LogValuer`**（延迟估值/脱敏钩子）：输出前最后一刻回调，实现 `Secret` 脱敏与按需懒计算。

#### Q27：`slog.Value` 里 `num uint64 + 指针` 不是 16 字节吗，为何说是 24 字节？
* 核对本机 Go 1.27 源码 `src/log/slog/value.go`，第二个字段不是单指针，而是 **`any`（16 字节空接口双字结构）**：
  * `_ [0]func()`（**0 字节**，编译期禁止外部写 `v1 == v2`）+ `num uint64`（**8 字节**）+ `any any`（**16 字节**）= **24 字节**。
* **零堆分配黑科技**：
  * 存整数（`Int64Value`）：动态值直接放 `num`，`any` 放小枚举常量 `KindInt64`（命中运行时全局只读表 `staticuint64s`）。
  * 存字符串（`StringValue`）：把 16 字节 `string` **劈成两半**——`num` 存 `len(s)`，`any` 的 8 字节 data 槽直接塞 `stringptr(unsafe.StringData(s))` 单指针，全程 `0` 堆分配。

#### Q28：官方 `log/slog` 与 `uber-go/zap` 比怎么样？
* **5 维客观对比**：`zap` 序列化快约 25%~30%（~100ns 差距，远小于毫秒级数据库/网络 I/O）且自带报错采样器；但 `zap` 无原生 `ctx` 链路参数且引入三方依赖树。`slog` 零外部依赖、原生贯穿 `ctx`、已成为 Go 生态统一门面（类似 Java SLF4J）。
* **双赢演进**：微内核预留 `WithHandler(slog.Handler)` 接口，未来极端网关场景可通过 `contrib/log/zap`（Uber 官方 `zapslog`）零业务改动热插拔 `zap` 引擎。

#### Q29：日志库是同步写磁盘还是异步写？写在哪里？同步写会不会严重拖慢微服务？
* **破除误区**：同步 `file.Write()` 只是把 200 字节拷进**操作系统内核 Page Cache（纯内存，~2~5µs）**，并非死等物理 SSD `fsync()`；**核心优势是进程意外崩溃时内核仍会把最后一条致命日志刷盘，留住案发现场**。
* **写入位置**：云原生 / K8s 部署默认写 `"stdout"`（由宿主机采集器外挂收集至 Loki/ELK）；传统虚拟机部署可配置本地文件路径。
* **双挡位设计**：默认 `Async: false`（保崩溃现场，满足 95% 微服务）；超高频场景一键开启 `Async: true` 切入后台 32KB 批量刷盘减少 99% 系统调用。

#### Q30：`AsyncWriter` 用 `slices.Clone` 会不会浪费内存？应用层最多只占 32KB 吗？
* **精确内存账（不止 32KB）**：
  * **稳态**：`32KB` `bufio.Writer` + `4096` 槽 `chan *[]byte` 空槽 `32KB` + 池内热缓冲块 ≈ **`64 KB ~ 128 KB`**。
  * **极端满队列峰值**（硬盘彻底卡死塞满 4096 条）：按每条 256B 算约 **`1 MB ~ 2 MB` 硬封顶**，第 4097 条走 `default` 非阻塞丢弃并计入 `Dropped()`，绝不 OOM。
* **消灭 GC 分配**：由于 `slog.JSONHandler` 复用字节数组，入队前必须拷贝；但用 **`sync.Pool` 借还闭环**（`Write` 借出、`loop` 写完或 `default` 丢弃时通过 `recycleBuf` 归还），并设 **`maxPooledBufCap = 16KB`** 防止偶发超大报文永久钉死池内存，即可将 `AsyncWriter.Write` 稳态压至 **`0 allocs/op`**。

#### Q31：`contextHandler.Handle` 的 `r slog.Record` 明明是值传递，为什么还要 `r.Clone()`？源码 `AddAttrs` 的 `slices.Grow` 一定会开新数组吗？多个协程的 `r.back` 是否不同？
* **原因**：`Record` 虽是值传递，但其第 6+ 个字段存在切片 `back []Attr` 中（只复制了切片头，共享底层数组）。多路日志分发（`MultiHandler`）并发处理同一条日志时，若不 `Clone` 会互相覆盖或串台。
* **源码 `AddAttrs` 解读**：
  1. 前 5 个字段优先填满栈数组 `front [5]Attr`（0 堆分配）；
  2. **官方抓贼报警器**：若 `cap(r.back) > len(r.back)`，标准库会偷瞄 `r.back[len]`，发现非零就自动 `Clip` 并在日志打印 `"!BUG: AddAttrs unsafely called on copy of Record made without using Record.Clone"`；
  3. `slices.Grow(r.back, n)` **仅在剩余空闲容量 `cap - len < n` 时才开新数组**。
* **无锁写时复制结论**：`r.Clone()` 内部只做 `r.back = slices.Clip(r.back)`（**0 堆分配**），把所有协程看到的**剩余空闲容量（`cap - len`）清零**；随后溢出时每个协程的 `r.back` 各自独立开辟新私有数组，**共享只读 + 私有写入，免锁且不串台**。

#### Q32：`AsyncWriter` 结构体包含哪几部分？`bufio.NewWriterSize(w, 32KB)` 怎么初始化，若 `w` 本身大于 32KB 怎么办？
* **3 模块 6 字段**：① 缓冲流水线（`bw *bufio.Writer` 仅归后台唯一 `loop` 协程独占免锁、`ch chan *[]byte`、`interval time.Duration`）；② 安全关停（`lock sync.RWMutex`、`closed bool`、`done chan struct{}`、`closeError error`）；③ 监控指标（`dropped atomic.Uint64`）。
* **并发关停防线**：`Write` 持读锁（多核并行零互斥），`Close` 持写锁并配合 `if !a.closed` 幂等关 `ch`（根治 `send on closed channel`）；`closeError` 在 `close(done)` 前写入、读取在 `<-done` 后，符合 Happens-Before。
* **`bufio.NewWriterSize` 源码行为**：语义是“**至少** `size` 字节”；若传入的 `w` 本身已是 `*bufio.Writer` 且 `len(b.buf) >= 32KB`（如 64KB），标准库直接返回原指针 `b`，**保留更大缓冲区且避免双重缓冲拷贝**。

#### Q33：`WithExtractor`/`WithHandler` 怎么组装？`ParseLevel` 怎么写？如何判断 `opts` 覆盖了 `Writer`？`strings.EqualFold`、`sync.OnceFunc`、`NewWithConfig` 为何返回 3 个字段？
* **三层 Handler 套娃组装**：终端引擎（`customHandler` 或 JSON/Text Handler）→ `baseHandler = baseHandler.WithAttrs(staticAttrs)` 预编译静态标签 → 最外层包 `&contextHandler{inner: baseHandler, extractors: slices.Clone(o.extractors)}`。
* **`ParseLevel`**：先 `strings.TrimSpace`、兼容 `"warning"` 别名、空串默认 `INFO`，其余委托标准库 `lv.UnmarshalText`。
* **精准判断是否覆盖 `Writer`**：`defaultOptions()` 故意留 `writer == nil`；依次填 `cfg`、执行 `opts...` 后，仅当 `o.customHandler == nil && o.writer == nil` 时才解析 `cfg.Output` 建目录开文件（单测传 `WithWriter(&buf)` 零垃圾文件）。
* **标准库细节**：
  * `strings.EqualFold` 原地折叠忽略大小写对比，**`0 allocs/op`**（优于 `ToLower` 分配新串）。
  * `sync.OnceFunc` / `sync.OnceValue` 天然幂等且并发安全；`closer` 严格**先 `aw.Close()` 排空缓冲，再 `logFile.Close()` 关句柄**（绝不关 `Stdout`/`Stderr`）。
  * `NewWithConfig` 返回 `(*Logger, func(), error)` 恰好对接 Google Wire 黄金三元组签名，停机时 `log` 排在逆序链最后收尾。

#### Q34：`New(opts...)` 如果开了异步怎么办，需要 `cleanup` 吗？`With()` 派生的子 Logger 会继承异步吗，为何 `closer` 必须留空 `nil`？
* **统一收尾**：让 `Logger` 实现标准 `io.Closer`（`Close() error`），`New(WithAsync(true))` 调用方直接 `defer logger.Close()`；`New` 不自行打开文件（`logFile = nil`），外部传入的 `*os.File` 遵循调用方自关。
* **子 Logger 共享机制**：`root.With("module", "pay")` 派生的子 Logger **会继承异步能力**，且与父 Logger **共享底层同一个 `AsyncWriter`、后台协程和 `*slog.LevelVar`**（零额外协程/内存）。
* **“谁创建，谁关闭（Owner Closes）”铁律**：子 Logger 故意留 `closer = nil`，防止某个业务模块随手 `defer child.Close()` 把全服务共享的异步通道和日志文件一锅端关闭！

#### Q35：精准业务行号怎么实现？传统大厂日志不是自带行号吗？打印出来的日志字段预期顺序是什么？
* **原因**：原生 `slog` 自带 `runtime.Callers(3, ...)` 所以能打准行号；但我们二次封装了一层 `prag/log`，若偷懒调 `l.slogger.Info(...)` 栈帧多了一层，所有行号都会歪到 `logger.go`！
* **解法**：重写私有 `log(ctx, 3, ...)` / `logf(ctx, 3, ...)`（先判 `Enabled` 短路，使 `Debugf` 关闭时**连 `fmt.Sprintf` 都根本不执行**）；全部 16 个对外入口（强制传 `ctx`：`Debug/Info/Warn/Error` + `f` 格式化版）均**一跳直调** `skip = 3`。
* **源码核实 `slog` 固定 7 字段输出顺序**：`time` → `level` → **`source`（第 3 位）** → `msg` → 静态预编译字段 → 本次调用业务字段 → `contextHandler` 注入的上下文字段。

#### Q36：`SetDefault` 里加 `slog.SetDefault(l.slogger)` 是什么意思？日志文件只能写 JSON 吗？
* **收编全进程日志度量衡**：自己的业务代码本来就走 `defaultLogger`；加 `slog.SetDefault(l.slogger)` 是为了把**第三方库/标准库调用原生 `slog.*` 及老式 `log.Printf` 的输出**统一收编进 `l.slogger`。
* **文件不限格式**：`.log` 文件本身可以写 JSON 或 Text，但生产环境通常在 Loki/ELK 采集器配 JSON 解析规则；不收编的话，三方库吐向 `stderr` 的纯文本既进不了 `app.log`，还会导致 JSON 解析失败而漏报 `ERROR` 告警。调用前需判 `l.slogger != nil` 防标准库 `slog.SetDefault(nil)` Panic。

---

### 第三部分：第 3 关 Code Review 揪出的 7 个真实 Bug 与实测验收成绩单

1. **`New` 与 `NewWithConfig` 未初始化 `l.level`（必崩 Nil Pointer Panic）**：调用 `l.level.Set(...)` 时 `l.level` 为 `nil`；现已抽出公共 `buildLogger` 统一 `lv := new(slog.LevelVar)`。
2. **动态热调级别失效**：`slog.HandlerOptions.Level` 传了静态值 `o.level` 而非原子指针 `lv`；已改为 `Level: lv`。
3. **静态服务标签被静默丢弃**：原代码写成 `baseHandler.WithAttrs(staticAttrs)` 漏了赋值返回值（`WithAttrs` 返回新 Handler！）；已改为 `baseHandler = baseHandler.WithAttrs(staticAttrs)`，并将 env 标签统一为 `"env"`。
4. **包级全局函数行号偏移 1 行**：原 `log.Info` 调 `Default().Info` 再调 `l.log(..., 3, ...)` 多了一层栈帧，导致 `AddSource` 指向 `logger.go`；已改为全部一跳直调 `Default().log(ctx, 3, ...)` / `Default().logf(ctx, 3, ...)`。
5. **缺失 `Logger.Close()` 与 Wire 签名对齐**：补齐 `(l *Logger) Close() error`（仅根 Logger 持有 `closer`），并将 `NewLoggerWithConfig` 统一命名为 `NewWithConfig(cfg, opts...) (*Logger, func(), error)`。
6. **`AsyncInterval` 被错误锁死 `>= 100ms`**：`WithAsyncInterval` 原判 `interval > defaultRefreshInterval`，`NewWithConfig` 原判 `< defaultRefreshInterval`，导致无法配置更短刷盘间隔（如 `10ms`）；均已改为 `> 0`。
7. **防呆与代码复用收口**：`for _, opt := range opts` 补 `opt != nil` 守卫；`SetDefault` 同步更新 `slog.SetDefault`；`async.go` 抽出 `recycleBuf` 消除 `Write` 满队列与 `loop` 归还池逻辑重复；统一全包官方英文 GoDoc 注释（包注释仅保留于 `logger.go`）。

* **第 3 关实测基准与覆盖率（Go 1.27.3 `-race`，Apple M5 Pro）**：
  * `log` 包 10 项验收标准全数通过，`-race` 零竞态，语句覆盖率 **`93.2%`**。
  * `BenchmarkDisabledDebug-18`：**`4.390 ns/op | 0 B/op | 0 allocs/op`**
  * `BenchmarkDisabledDebugf-18`：**`4.257 ns/op | 0 B/op | 0 allocs/op`**
  * `BenchmarkSyncLoggerInfo-18`：**`296.0 ns/op | 0 B/op | 0 allocs/op`**
  * `BenchmarkAsyncWriterWrite-18`：**`261.6 ns/op | 0 B/op | 0 allocs/op`**

### 第四部分：第 3 关测试代码编写思路（[log_test.go](../log/log_test.go)）
* **两个关键测试桩设计**：
  * `safeBuffer`：带 `sync.Mutex` 的 `bytes.Buffer`，避免异步后台刷盘协程写缓冲时测试桩自身触发 `-race` 假报警。
  * `blockingWriter`：用 `started` + `release` 双通道确定性阻塞后台 `loop` 协程，取代脆弱的 `time.Sleep`，毫秒级稳定复现队列满背压。
* **逐项对应 `AC-1` ~ `AC-10`**：
  * `TestSecretRedaction`：负向断言无明文 + 正向断言含 `***REDACTED***`，覆盖 `%s/%v/%+v/%#v`、`json.Marshal`、`slog` JSON/Text、`Infof` 与 `.Expose()`。
  * `TestNewWithConfigAndValidation`：用 `t.TempDir()` 测自动建目录落盘与幂等双调 `cleanup()`；同时验证 `WithWriter` 覆盖时绝不在磁盘创建文件、`WithHandler` 仍保留静态 `ServiceInfo` 和 `contextHandler`。
  * `TestContextInjectionAndExtractors`：串联 `ServiceInfo` + `ContextWithAttrs` + 多提取器（含 `nil` 提取器防呆），并破坏式篡改 `AttrsFromContext` 返回切片验证深拷贝。
  * `TestDerivedLoggerAndDynamicLevel`：验证子 Logger 保留 `contextHandler`、联动父 `SetLevelString("debug")`，且 **`child.Close()` 不影响父 `AsyncWriter` 正常刷盘**。
  * `TestAccurateCallerSource`：先用 `t.Cleanup` 还原全局 `Default()` 防测试污染，再用 **`runtime.Caller(0) + 1` 动态算行号**（避免日后加注释导致硬编码行号全部报错），一次验齐全部 10 个实例与包级调用点。
  * `TestAsyncFlushAndZeroLoss`：真实文件异步写 1,000 条 JSON 后立刻 `cleanup()`，再逐行 `bufio.Scanner` + `json.Unmarshal` 验证零丢失、零截断、零乱码。
  * `TestAsyncBackpressureAndCloseSafety`：确定性阻塞下突发写入 100 条（限时 2s 防卡死）断言 `Dropped() > 0`、`>16KB` 超大报文绕过池、8 协程并发 `Close()` 幂等、关后写入返回 `io.ErrClosedPipe` 及定时 Ticker 刷盘。
  * `TestConcurrentStress`：64 协程共享父 `ctx` 并发打同步/异步日志、扇出 `ContextWithAttrs`、动态切 `SetLevel` 和原子切换 `SetDefault`。
  * **4 项 Benchmark**：分别证明过滤路径（`Debug`/`Debugf` 跳过 `fmt.Sprintf`）、同步 `Info` 与 **`sync.Pool` 预热后的 `AsyncWriter.Write`** 全部达成 **`0 allocs/op`**。

---

## 第六章：后续关卡复盘预留区（第 4 关 ~ 第 12 关）

* **第 4 关：`config`（多源配置 + `${ENV:default}` + `AtomicValue[T]`）** *(进行中)*
* **第 5 关：`tx` + `health` + `app`（优雅启停状态机）** *(待推进)*
* **第 6 关 ~ 第 12 关**：*(随进度持续追加)*
