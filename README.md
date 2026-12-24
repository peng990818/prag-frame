# prag-frame

> **务实、强约束、协议无关的现代云原生 Go 微服务框架**  
> Module: `github.com/peng990818/prag-frame` · Go `1.22+` · License: MIT

---

## 一、 核心设计信条

`prag-frame` 专为**“所有后续业务项目严格按统一架构落地，且当需求超出内置能力时可平滑无侵入扩展”**而设计，确立三条核心铁律：

1. **强约束分层 + AST 架构守护**：业务工程强制遵循 Clean Architecture 四层架构（`cmd -> server -> service -> biz <- data`）与 Wire 编译期依赖注入；官方 CLI 内置 `prag doctor` 静态扫描器（基于 `go/ast`），在本地与 CI 阶段自动拦截违规跨层 `import`，从工具层面杜绝架构腐化。
2. **协议无关的双引擎微内核**：利用 Go 1.22+ 泛型打通 HTTP 与 gRPC 方法签名，免除“所有内部接口都必须先写 `.proto`”的繁琐枷锁；HTTP 与 gRPC 共享同一套生命周期管理（`App`）、注册期预编译洋葱中间件链、双协议无损错误（`errors`）与上下文元数据（`metadata`）。
3. **微内核零臃肿 + 多模块生态扩展（`contrib/*`）**：核心 `go.mod` 仅保留运行时最小依赖与 OpenTelemetry 纯接口层（API）；GORM、Redis、Etcd、Prometheus Exporter 以及未来的 MQ、定时任务、配置中心等全部作为独立 `go.mod` 子模块接入，按需引入、互不污染。

---

## 二、 实时开发进度看板（Development Roadmap & Progress）

> 本看板随关卡推进与架构演进实时更新。

### 阶段 A：微内核纯原语（打地基）

| 关卡 | 目标模块 | 核心交付内容 | 状态 |
| :--- | :--- | :--- | :--- |
| **第 0 关** | 仓库与环境基线 | Go 现代工具链对齐、`go.mod`、MIT `LICENSE`、`.gitignore` 初始化 | ✅ 已完成 |
| **第 1 关** | `errors` | 不可变 `*Error`、HTTP <-> gRPC 双协议无损映射（`ErrorInfo`）、11 组语义构造函数、`IsServerFault` 熔断分类；`-race` 覆盖率 `88.0%`，`BenchmarkNewError` `0 allocs/op` | ✅ 已完成 |
| **第 2 关** | `metadata` & `transport` | 跨协议全小写 `Metadata`（`Reader` 编译期只读、入/出站 Context 隔离、扇出 `Clone`）、`Server`/`Endpointer`/`Header`/`Transporter` 契约；`-race` 覆盖率 `97.1%` / `93.3%`，`BenchmarkMetadataGet` `0 allocs/op` | ✅ 已完成 |
| **第 3 关** | `log` | 基于 `log/slog` 的上下文日志（强制 `ctx`、`Secret` 四重脱敏、配置注入 + Wire 三元组、`sync.Pool` 零分配异步双挡）；`-race` 覆盖率 `93.2%`，异步稳态与过滤路径均 `0 allocs/op` | ✅ 已完成 |
| **第 4 关** | `config` | 多源配置引擎（File + `${ENV:default}` 宏替换、启动校验、`sync/atomic.Pointer[T]` 无锁热更新） | 🚧 进行中 |
| **第 5 关** | `tx`, `health`, `app` | 跨层声明式事务接口 `InTx`、健康/就绪探针中心、K8s `DrainTimeout` 零损摘流与优雅停机编排器 | ⏳ 待开发 |

### 阶段 B：双传输引擎与 9 大治理中间件

| 关卡 | 目标模块 | 核心交付内容 | 状态 |
| :--- | :--- | :--- | :--- |
| **第 6 关** | `middleware`（基础治理） | 注册期预编译洋葱链（请求期零闭包分配）+ `Selector` 路由匹配；`recovery`、`metadata`、`logging`、`timeout`、`validate` | ⏳ 待开发 |
| **第 7 关** | `middleware`（可观测与防雪崩） | OTel API `tracing` & RED `metrics`（未注入 SDK 时零分配 No-Op）、自适应 `ratelimit`、防弱网误判 `circuitbreaker` | ⏳ 待开发 |
| **第 8 关** | `transport/http` & `transport/ops` | Go 1.22+ 路由与 `Handle[Req, Resp]` 泛型直通；独立内网运维端口（`:9090` 承载 `/healthz`、`/readyz`、`/metrics`、可选 `pprof`） | ⏳ 待开发 |
| **第 9 关** | `registry` & `transport/grpc` | 服务注册发现抽象 + 静态/内存默认实现；gRPC 拦截器桥接、`prag:///` 发现解析器、超时降级防死锁停机 | ⏳ 待开发 |

### 阶段 C：工程化工具链、`contrib` 生态与实战示范

| 关卡 | 目标模块 | 核心交付内容 | 状态 |
| :--- | :--- | :--- | :--- |
| **第 10 关** | `cmd/prag` | 官方 CLI：`prag new`（生成标准四层工程）、`prag add domain`、`prag doctor`（`go/ast` 架构违规扫描器） | ⏳ 待开发 |
| **第 11 关** | `contrib/*` | 四大独立子模块：`contrib/metrics/prometheus`、`contrib/orm/gorm`（防嵌套死锁事务）、`contrib/cache/redis`、`contrib/registry/etcd` | ⏳ 待开发 |
| **第 12 关** | `examples/user-service` & 压测 | 全链路示范微服务（Wire DI + HTTP/gRPC + Prometheus + 事务）、`make bench` 全套基准报告与文档收官 | ⏳ 待开发 |

---

## 三、 整体架构设计视图

### 3.1 模块拓扑与依赖边界图

```mermaid
flowchart TB
    subgraph BizApp["业务微服务工程 (由 prag new 生成)"]
        CMD["cmd/service (Wire 编译期组装)"]
        API["api/v1 (DTO 契约 & 错误原因枚举)"]
        SRV["internal/server (HTTP + gRPC + Ops 装配)"]
        SVC["internal/service (DTO 与 DO 转换适配)"]
        BIZ["internal/biz (纯净领域模型 DO & Repo 接口)"]
        DATA["internal/data (持久化 PO & Repo 实现)"]
    end

    subgraph Core["prag-frame 微内核 (根 go.mod · 极简依赖)"]
        APP["app (生命周期状态机 & 信号编排)"]
        MW["middleware (9 层预编译洋葱治理链)"]
        TR_HTTP["transport/http (Go 1.22 路由 & 泛型 Handler)"]
        TR_GRPC["transport/grpc (拦截器桥接 & prag:/// 解析)"]
        TR_OPS["transport/ops (独立内网端口: health / metrics / pprof)"]
        PRIM["核心原语: errors | config | log | metadata | registry | tx"]
        OTEL_API["OpenTelemetry 标准 API (默认零分配 No-Op)"]
    end

    subgraph Contrib["prag-frame/contrib 官方扩展生态 (独立子 go.mod)"]
        C_GORM["contrib/orm/gorm (实现 tx.Transaction & OTel 慢日志)"]
        C_REDIS["contrib/cache/redis (go-redis/v9 & OTel Hook)"]
        C_ETCD["contrib/registry/etcd (租约保活 & Watch 增量推送)"]
        C_PROM["contrib/metrics/prometheus (OTel Exporter & Go Runtime)"]
    end

    CMD --> SRV
    SRV --> SVC
    SVC --> API
    SVC --> BIZ
    DATA -. "依赖倒置 (实现接口)" .-> BIZ

    SRV --> APP
    SRV --> TR_HTTP
    SRV --> TR_GRPC
    SRV --> TR_OPS
    TR_HTTP --> MW
    TR_GRPC --> MW
    MW --> PRIM
    MW --> OTEL_API
    BIZ --> PRIM

    DATA --> C_GORM
    DATA --> C_REDIS
    CMD --> C_ETCD
    SRV --> C_PROM

    C_GORM -. "实现 tx & health 接口" .-> PRIM
    C_ETCD -. "实现 registry 接口" .-> PRIM
    C_PROM -. "接入 OTel MeterProvider" .-> OTEL_API
```

### 3.2 双协议统一请求生命周期序列图

```mermaid
sequenceDiagram
    autonumber
    participant Client as "调用方 (HTTP / gRPC)"
    participant Trans as "Transport 层 (HTTP Mux / gRPC Server)"
    participant MW as "预编译洋葱中间件链 (9 层治理)"
    participant Svc as "internal/service (协议适配层)"
    participant Biz as "internal/biz (领域业务层)"
    participant Data as "internal/data (数据设施层)"

    Client->>Trans: 发起请求 (JSON+Header 或 Protobuf+MD)
    Trans->>Trans: 注入 Transporter 上下文 (协议/路由模板/Header)
    Trans->>Trans: 反序列化请求体为强类型 Request DTO
    Trans->>MW: 进入统一 Handler(ctx, req)
    Note over MW: 入站: Recovery -> Metadata -> Tracing -> Metrics -> Logging -> Timeout -> RateLimit -> Validate
    alt 触发限流 / 参数校验失败 / 超时
        MW-->>Trans: 直接短路返回标准 *errors.Error (如 429 / 400 / 504)
    else 治理放行
        MW->>Svc: 调用业务方法(ctx, *ReqDTO)
        Svc->>Svc: DTO -> DO 领域对象转换
        Svc->>Biz: 执行领域用例 Usecase(ctx, *DO)
        Biz->>Data: tx.InTx 开启事务并调用 Repo 接口
        Data-->>Biz: PO -> DO 转换并返回结果
        Biz-->>Svc: 返回 DO 或语义化错误 (errors.NotFound 等)
        Svc-->>MW: DO -> RespDTO 转换返回
    end
    Note over MW: 出站: 记录耗时直方图 -> 写入带 trace_id 访问日志 -> 闭合 OTel Span
    MW-->>Trans: 返回 (*RespDTO, error)
    Trans->>Client: 协议编码 (HTTP JSON 信封 或 gRPC Status+ErrorInfo)
```

### 3.3 K8s 云原生零损摘流与优雅停机状态机

```mermaid
stateDiagram-v2
    [*] --> Initializing: 加载 Config + 强校验 + Wire 依赖初始化
    Initializing --> Starting: 启动内网 Ops 端口 + 并发启动 HTTP/gRPC 监听
    Starting --> Registering: 端口就绪后置 Health=SERVING 并向注册中心注册
    Registering --> Running: 正常承载生产流量

    Running --> Draining: 收到 SIGTERM / SIGINT 信号
    note right of Draining
        防 502 关键摘流窗口:
        1. 立即将 /readyz 置为 503 NOT_SERVING
        2. 立即从注册中心 Deregister 摘除实例
        3. 保持端口继续接单并等待 DrainTimeout (如 3s)
    end note

    Draining --> StoppingServers: 进入 StopTimeout 倒计时
    note right of StoppingServers
        并发关闭 HTTP Shutdown 与 gRPC GracefulStop
        gRPC 超时自动降级强制 Stop 防止流式长连接死锁
    end note

    StoppingServers --> CleaningResources: 在途请求全部归零
    note right of CleaningResources
        执行 Wire cleanup 逆序链:
        依次释放 GORM 连接池 / Redis / Tracer Flush
    end note

    CleaningResources --> [*]: 进程以 Exit 0 干净退出
```

---

## 四、 目录规范与架构红线

### 4.1 框架仓库目录规划

```text
prag-frame/
├── go.mod                      # 微内核模块 (Go 1.22+)，保持极简依赖树
├── go.work                     # 本地多模块工作区 (core + cmd/prag + contrib + examples)
├── app.go / options.go         # App 生命周期编排器（并发启动、摘流窗口、按序停机）
├── errors/                     # [已完成] 统一双协议错误体系（HTTP <-> gRPC 无损映射）
├── metadata/                   # [已完成] 跨服务上下文元数据（Reader 只读视图、入/出站隔离、并发安全）
├── transport/                  # [已完成/契约] 传输统一契约与 HTTP / gRPC / Ops 引擎
├── middleware/                 # 9 大协议无关预编译洋葱中间件 + Selector
├── log/                        # [已完成] 基于 log/slog 的上下文日志（Secret 脱敏、零分配异步双挡、精准行号）
├── config/                     # [进行中] File + Env 宏展开 + 校验 + AtomicValue[T] 无锁热更新
├── health/                     # 健康与就绪探针中心
├── tx/                         # 无侵入跨层事务传播接口 InTx(ctx, fn)
├── registry/                   # 服务注册与发现抽象接口
├── cmd/prag/                   # 官方 CLI（new / add domain / doctor AST 架构扫描）
├── contrib/                    # 官方可插拔子模块（gorm / redis / etcd / prometheus）
├── examples/user-service/      # 严格按框架标准构建的端到端示范微服务
└── docs/                       # 开发者手册与架构复盘文档
```

### 4.2 业务微服务标准结构（由 `prag new` 生成）

```text
<service-name>/
├── api/<domain>/v1/            # 契约层：DTO（请求/响应）、错误原因常量、可选 .proto
├── cmd/<service-name>/         # 装配入口：main.go + wire.go（仅做依赖组装）
├── configs/config.yaml         # 标准配置模板
├── internal/
│   ├── conf/                   # 强类型 Config 与启动自检
│   ├── server/                 # 传输装配层：HTTP / gRPC / Ops 实例化与中间件挂载
│   ├── service/                # 协议适配层：DTO <-> DO 转换并调用 biz
│   ├── biz/                    # 核心领域层：DO、Usecase、Repo 接口（纯 Go，零三方基础设施依赖）
│   └── data/                   # 基础设施层：PO 映射与 Repo 接口实现（GORM / Redis / 下游 RPC）
├── deploy/                     # Dockerfile 与 K8s 部署模板
└── Makefile                    # make wire / make doctor / make test / make bench / make run
```

**`prag doctor` 强制依赖红线**：
* 严格单向依赖链：`cmd` → `server` → `service` → `biz` ← `data`。
* `internal/biz` **严禁** `import` `internal/data`、`internal/service`、`gorm.io/*`、`net/http`、`google.golang.org/grpc`。
* `internal/service` **严禁** 越过 `biz` 直接 `import` `internal/data`。

---

## 五、 核心微内核接口契约

```go
// 1. 服务/工作负载生命周期契约（HTTP / gRPC / Ops / MQ Consumer / Cron 统一实现）
type Server interface {
    Start(ctx context.Context) error
    Stop(ctx context.Context) error
}

// 2. 可选注册端点契约（避免强迫无端口的后台 Worker 实现地址暴露）
type Endpointer interface {
    Endpoint() (*url.URL, error)
}

// 3. 协议无关的统一请求处理与洋葱中间件契约
type Handler func(ctx context.Context, req any) (reply any, err error)
type Middleware func(Handler) Handler

// 4. 单次请求传输载体契约（屏蔽 HTTP 与 gRPC 底层差异）
type Transporter interface {
    Kind() Kind            // KindTCP | KindUDP | KindHTTP | KindGRPC | KindOps
    Endpoint() string
    Operation() string     // 统一路由模板（如 "POST /api/v1/users" 或 "/user.v1.User/Create"）
    RequestHeader() Header // 按需零拷贝读写 Header
    ResponseHeader() Header
}

// 5. Clean Architecture 无侵入事务传播契约（供 biz 层声明式编排）
type Transaction interface {
    InTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// 6. 主动健康探测契约（DB / Redis 等依赖统一接入 /readyz）
type Checker interface {
    Name() string
    Check(ctx context.Context) error
}
```

---

## 六、 可观测性、安全隔离与性能压测体系

1. **业务端口与运维端口物理隔离**：业务流量走 `:8000`（HTTP）/ `:9000`（gRPC）；内部运维探针 `/healthz`、`/readyz`、Prometheus `/metrics` 与可选 `/debug/pprof/*` 统一收敛到独立内网端口 `ops :9090`，杜绝指标信息与性能采样接口暴露公网。
2. **统一结构化日志底座（`prag-frame/log`）**：全入口强制 `ctx` 传播、四重 `Secret` 自动脱敏、`slog.SetDefault` 收编三方库统一格式与输出目的地，并提供同步（OS Page Cache 保崩溃现场）与异步（`sync.Pool` 零分配批量刷盘）双挡位自由切换。
3. **统一 RED 黄金指标 + 防高基数**：框架内置采集 `prag_server_requests_total`、`prag_server_request_duration_seconds` 与 `prag_server_requests_in_flight`，强制按路由模板聚合标签，配合 `contrib/metrics/prometheus` 开箱对接 Grafana 大盘。
4. **三层性能压测标准**：
   * **微基准（`make bench`）**：`go test -bench=. -benchmem -cpu=1,4,8 ./...`，紧盯单次分配 `allocs/op` 与并发锁竞争。
   * **端到端极限压测**：HTTP（`wrk` / `oha`）与 gRPC（`ghz`）验证 QPS、P99 尾延迟及限流 `429` 防雪崩恢复能力。
   * **火焰图定位**：通过内网 `:9090/debug/pprof/profile` 定位 CPU 与内存热点。

---

## 七、 三级平滑扩展机制与学习文档

当未来业务需求超出当前内置能力时，按以下方式无痛扩展：
1. **接入新型工作负载**（如 Kafka/RocketMQ 消费者、分布式定时任务）：实现 `transport.Server` 接口并传入 `prag.New(...)`，天然复用信号监听与优雅停机。
2. **接入新型基础设施**（如 Nacos、ClickHouse、OSS）：在 `contrib/<category>/<name>` 新增独立子模块，实现对应核心抽象接口，对既有服务零侵入。
3. **增强跨协议治理**（如灰度路由、多租户隔离、统一鉴权）：编写单个 `middleware.Middleware` 结合 `metadata`，一次生效 HTTP 与 gRPC 全链路。

📖 **深度复盘与开发手册**：查看 [docs/DEV_HANDBOOK.md](docs/DEV_HANDBOOK.md)（完整记录研发过程中的 Go 运行时底层原理、生产暗坑防御细节、编码注意事项及每关 Code Review 复盘）。
