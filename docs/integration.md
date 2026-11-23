# 业务服务端接入 · 0.7.12

本文写给接入 DeviceTrust 的业务后端：App 怎样把设备交给风控，后端怎样查询设备环境、评估业务事件，以及同一开发者的多个 App 怎样关联到同一台手机。

所有判断都在服务端完成。App 只负责采集和签名上报，结论不经过 App。

## 1. 基本概念

| 名称 | 谁持有 | 说明 |
|---|---|---|
| appId | App、业务后端 | 在工作台“应用管理”创建应用得到，公开 |
| appKey | 仅业务后端 | 创建时只显示一次；所有 `/v1/*` 后端接口以 `Authorization: Bearer <appKey>` 调用 |
| deviceId | 平台签发 | 同一 App 内一台设备的稳定 ID：卸载重装、清除数据后重新登记，平台认出是同一台设备会沿用原 ID（见 6.3）；不能作为登录或授权凭据 |
| linkId | 平台计算 | 同一台手机在你多个 App 中的设备归为一组，见第 6 节 |
| eventId | 业务后端 | 一次业务请求的唯一 ID，由后端生成并持久保存，用于幂等 |
| reportId | 平台签发 | 一次签名上报；App 上传后得到，交回业务后端查询 |

## 2. 整体流程

```
App 启动（用户同意后）
  SDK.initialize ──► 业务后端 POST /device/prepare ──► 平台 POST /v1/challenges
                 ◄── challenge ◄──────────────────────
  SDK 签名、加密上报 ──► 平台 /v1/secure ──► 返回 deviceId、reportId

用户执行登录、注册、领券、支付等操作
  App ──► 业务后端：认证账号，生成 eventId、requestHash
          业务后端 ──► 平台 POST /v1/challenges（绑定账号、eventId、requestHash）
  App 采集并上报 ──► 平台 /v1/secure ──► reportId
  App ──► 业务后端：提交 reportId
          业务后端 ──► 平台 POST /v1/verdicts  查询设备环境
                   └─► 平台 POST /v1/events    评估业务事件（可选）
          业务后端按结论放行、核验或拒绝
```

挑战只有 3 分钟有效且只能使用一次。挑战绑定了账号、eventId 和 requestHash，偷来的报告无法挪用到别的账号或请求上。

## 3. 准备工作

0. 在工作台登录页“注册新团队”（平台关闭注册时，请平台管理员或团队管理员发邀请链接）。团队之间数据完全隔离：只能看到本团队的应用、设备、事件和关系图谱。团队管理员可在“团队成员”邀请同事，角色分为管理员（应用、密钥、策略、成员）、运营（查看并复核、处置事件）、只读。
1. 在工作台“应用管理”创建应用，包名填写 Android `applicationId`，保存 appId 和 appKey。
2. 在“接入保护”填写 APK 签名证书的 SHA-256。可以在 App 中读取，也可以用 `apksigner verify --print-certs app.apk` 查看。填写后平台会比对每次上报的签名，并用硬件证明核对包名和签名（第 5 节）。
3. 你的业务后端实现 `POST /device/prepare`（第 4.1 节）。
4. App 在 Activity 的 `dispatchTouchEvent` 中调用 `TouchAudit.record(event)`，平台据此识别模拟点击（脚本、按键精灵、无障碍手势、`input tap`）：

   ```java
   @Override public boolean dispatchTouchEvent(MotionEvent event) {
       TouchAudit.record(event);
       return super.dispatchTouchEvent(event);
   }
   ```
5. 如需基站、定位与网络的交叉校验，App 取得定位权限后调用 `EnvironmentCollector.collect(..., CELL, LOCATION)`。没有授权时这些规则不参与评分，不会误判。

6. 证书 pin：`Config` 的 pins 同时用于你的 businessUrl 和平台 API，证书链中任一证书的 SPKI 命中即通过。建议同时 pin 签发 CA（中间证书与根证书），只 pin 叶子证书会在证书换密钥续签后连不上。平台当前证书链：叶子 `AU7LGDAFJUgs4HkcpRf1O7/6OU9avVMvle6wTsAK5m4=`，TrustAsia DV TLS RSA CA 2024 `X4AGLwdqSLcL//rYNWWFtfT1CnCt94N7jSHB6cabFBU=`，TrustAsia TLS RSA Root CA `ViiHLiRf5mFIuAut6snED2JS5kL6lZWuzks+ili4/UY=`。你自己后端的证书链要一并计入。
7. 轻量采集（0.7.12 起）：娱乐、工具类应用不需要完整检测时，可以关掉本机端口扫描（约 2 秒）和风险应用名单：

   ```java
   DeviceTrustClient.Config config = new DeviceTrustClient.Config(appId, businessUrl, pins)
       .scanPorts(false)        // 不扫描 127.0.0.1 端口：Frida、调试端口、局域网暴露端口规则不再参与评分
       .checkRiskApps(false);   // 不查询风险应用名单：风险应用规则不再参与评分
   ```

   关闭的项目上报为“未开启”，对应规则不加分，也不会误判。ANDROID_ID 与 Widevine 摘要不能在启动登记中关闭：它们是卸载重装后认回同一 deviceId 的依据（6.3）。

SDK 采集内容（隐私政策需写明“用于安全风控”）：设备与系统参数、ANDROID_ID、指定风险应用是否安装（固定名单，不读取应用列表）、无障碍服务状态、本机监听端口号、网络类型与运营商；授权后包括基站与定位。

## 4. 接口

所有请求和响应都是 JSON，都需要 `Authorization: Bearer <appKey>`。API 地址为 `https://devicetrust-sdk-api.lingzidev.com`。

### 4.1 启动登记：`/device/prepare`（由你的后端实现）

App 启动时 SDK 调用 `{businessUrl}/device/prepare`，请求体为 `{"appId","installationId","keyId"}`。后端代为申请一个启动挑战，然后把挑战原样返回：

```
POST /v1/challenges
{
  "appId": "APP_ID",
  "eventId": "startup-<随机值>",
  "accountId": "guest:<sha256(installationId)>",
  "type": "device_init",          // keyId 非空时用 device_refresh
  "clientIp": "<App 的公网 IP>",
  "context": {"requestHash": "<sha256 业务意图>"},
  "keyId": "<App 传来的 keyId>"
}
```

返回给 App 的内容：`{"appId": "APP_ID", "platformUrl": "https://devicetrust-sdk-api.lingzidev.com", "challenge": <挑战响应>}`。

这个接口是公开的，只能用来登记设备，不发放任何业务授权，需要限制访问频率。

要用 `/v1/verdicts` 核对启动登记的结果时，后端需要当时的 eventId 和 accountId：可以在 prepare 时按 installationId 保存 eventId，App 登记后把 `reportId` 和 installationId 交回（0.7.12 起 `initialize` 的返回值带 `installationId`，也可调用 `DeviceTrust.installationId(context)`）。App 交回的值不需要信任：与报告不匹配时平台返回 403。Go 参考实现见 `internal/platform/startup.go`。

### 4.2 业务挑战：`POST /v1/challenges`

用户发起敏感操作时，后端先认证账号，再申请挑战：

```json
{
  "appId": "APP_ID",
  "eventId": "login-20261116-0001",
  "accountId": "u_10086",
  "type": "login",
  "clientIp": "203.0.113.10",
  "context": {"requestHash": "REQUEST_SHA256"},
  "keyId": "App 上传的 keyId，首次为空"
}
```

- `requestHash` 是后端对“方法 + 路径 + 账号 + 完整业务参数”计算的 SHA-256，不能接受 App 传来的值。算法见 `pkg/businessguard.HashRequest`。
- 把响应**原样**交给 App，App 调用 `SecureReporter.upload` 后会得到 `reportId`。响应里可能带 `lanTargets`（同局域网其他设备的内网地址，供 SDK 探测），不要删减字段。

### 4.3 查询设备环境：`POST /v1/verdicts`

拿到 App 交回的 reportId 后查询，这是大多数业务需要的接口：

```json
{"appId": "APP_ID", "reportId": "REPORT_ID", "eventId": "login-20261116-0001", "accountId": "u_10086"}
```

`eventId` 和 `accountId` 必须与申请挑战时一致，否则返回 403；报告超过 15 分钟返回 410。响应示例：

```json
{
  "reportId": "…",
  "deviceId": "…",
  "linkId": "…",
  "keyStatus": "active",
  "riskScore": 85,
  "riskLevel": "high",
  "envScore": 85,
  "businessScore": 0,
  "factors": [
    {"code": "boot_state_spoofed", "points": 40, "source": "client"},
    {"code": "network_interface_mismatch", "points": 30, "source": "client"}
  ],
  "app": {"package": "com.example.app", "signer": "matched", "attestation": "none", "issue": "boot_unlocked"},
  "linked": {"devices": 1, "apps": 1, "maxRiskScore": 90, "highRisk": 1},
  "lan": {"devices": 6, "adbPeers": 2},
  "observedIp": "113.87.130.104",
  "region": {"country": "中国", "province": "广东省", "city": "深圳市", "isp": "电信"},
  "reportedAt": "2026-11-16T10:00:00Z"
}
```

| 字段 | 含义 |
|---|---|
| riskScore / riskLevel | 设备总分 0–100，等于 envScore + businessScore（上限 100）；low < 30 ≤ medium < 70 ≤ high |
| envScore | 最新一次上报的设备环境分（环境恢复后下次上报即降分） |
| businessScore | 该设备 7 天内业务事件中业务行为规则的最高分（不含当时的环境分） |
| factors | 命中的规则，代码表见第 8 节 |
| keyStatus | `active`，或 `revoked`（已在工作台停用） |
| app.signer | `matched` 签名一致；`mismatch` 签名不符（疑似重打包）；`unknown` 未上报；`unconfigured` 工作台未填写证书 |
| app.attestation | `tee` / `strongbox`：硬件证明确认包名、签名且启动链锁定；`none`：没有通过 |
| app.issue | 硬件证明未通过的原因：`boot_unlocked`、`app_mismatch`、`revoked`、`unverified`、`keystore_failed`（设备 Keystore 无法生成证明，SDK 改用无证明密钥登记；仅在未开启“要求硬件证明”时出现） |
| recovery | 良好使用恢复：goodDays 已积累的良好使用天数，discount 本次减免的分数（见 6.4） |
| linked | 这台手机在你其他 App 中的设备数、涉及应用数、其中最高风险分和高风险设备数 |
| lan | 24 小时内与它处于同一局域网的其他手机数（跨你的所有 App）；`adbPeers` 为 SDK 探测到开放 ADB 无线调试的同网设备数 |

建议处理方式：`high` 时拒绝或要求更强的核验（短信、人脸）；`medium` 时加验证；`app.signer = mismatch` 或 `app.issue = app_mismatch` 时直接拒绝；`linked.highRisk > 0` 表示这台手机在别的 App 中出现过高风险，可以从严处理。

### 4.4 按设备 ID 查询历史：`POST /v1/devices/query`

```json
{"appId": "APP_ID", "deviceId": "DEVICE_ID"}
```

返回这台设备最近一次上报的结论，格式与 4.3 相同。它只是历史档案，不能证明设备此刻在场；实时请求请用 4.3。

### 4.5 业务事件评估：`POST /v1/events`

需要账号、活动、支付等业务维度的风险时（多账号、同设备集中注册、频繁领取、支付工具轮换等），提交事件：

```json
{
  "appId": "APP_ID", "eventId": "login-20261116-0001", "reportId": "REPORT_ID",
  "accountId": "u_10086", "type": "register", "clientIp": "203.0.113.10",
  "context": {"requestHash": "REQUEST_SHA256", "campaignId": "…", "amountMinor": 1000, "currency": "CNY"}
}
```

账号、类型、IP 和 context 必须与挑战一致。响应包含 `score`、`action`（observe / verify / hold）、`reasons` 和 `mode`。执行模式下还需要调用 `/v1/decisions/claim` 领取执行授权，再用 `/v1/executions` 回执，详见 `docs/secure-protocol.md` 与 `docs/business-risk.md`。

## 5. 应用身份校验

同一个 appId 只应由你自己签名的 App 使用。平台从两个层面判断：

1. **签名比对**（每次上报）：SDK 上报 APK 签名证书摘要，平台与“接入保护”中填写的证书比对。不一致时命中 `app_signature_mismatch`（40 分），verdict 中 `app.signer = mismatch`。这一层由 App 自报，被 Hook 时可能伪造。
2. **硬件证明**（设备登记时）：SDK 生成密钥时总会附带平台的挑战值，Android Keystore 会签发证书链。平台用 Google 根证书和每日更新的吊销列表验证证书链，并读取硬件写入的包名、签名证书和启动状态：
   - 包名或签名不符：`attested_app_mismatch`（60 分）
   - 证书已吊销（例如泄露的 keybox）：`attestation_revoked`（40 分）
   - Bootloader 未锁定：`attested_boot_unlocked`（25 分）
   - 全部通过：verdict 中 `app.attestation = tee` 或 `strongbox`

默认情况下证明未通过只扣分，不拒绝上报。在“接入保护”开启“硬件证明”后，未通过证明的设备会被直接拒绝，适合支付等高风险业务，开启前应先在目标机型上验收。

## 6. 跨应用设备关联

每个 App 在手机里有各自的 Keystore 密钥，所以 deviceId 按 App 区分。平台另外计算 linkId，把同一台手机在你多个 App 中的设备归为一组：

| 依据 | 条件 | 说明 |
|---|---|---|
| 同一开发者设备标识 | 各 App 使用**同一个签名证书** | Android 8 起 ANDROID_ID 按签名证书和用户隔离；同一签名的 App 在同一台手机上读到相同的值，换签名的 App 读不到 |
| 同一次开机 | 硬件参数一致，且开机时刻相差不超过 2 秒 | 不依赖签名；两个 App 需在同一次开机期间上报过 |

关联一经建立就会保存，手机重启或 App 重装后依然有效（重装后得到新的 deviceId，但 linkId 不变）。工作台“设备 → 关联与轨迹”会列出同一台手机在其他 App 中的设备。

注意事项：

- 关联需要 SDK 0.7 及以上版本。SDK 会采集 ANDROID_ID，请在隐私政策中写明“设备标识用于安全风控”。
- 关联依据是客户端观测，可能被改机工具篡改。它是风险线索，不能作为身份证明。
- verdict 的 `linked` 只给出汇总，不会把其他 App 的 deviceId 透露给当前 App 的后端。
- 工作台只列出本团队应用中的关联设备。同一台手机若在**其他团队**的应用里最近 30 天被评为高风险，本次上报记 `linked_risk_elsewhere`（20 分），设备详情显示“其他接入方的风险结论”（接入方数量、高风险安装数、最高分），不显示对方的应用、账号或事件。

## 6.1 局域网聚集（工作室识别）

SDK 0.7.4 起上报 `lan`：Wi-Fi / 有线网络（包括被系统标成移动网络的 eth0，常见于箱式和云手机）的内网地址、网段、网关、DNS。工作台设备列表和详情会显示内网 IP，可按内网 IP 搜索，方便对应到具体手机。

平台用两种依据判断“同一局域网”：

| 依据 | 说明 |
|---|---|
| 路由器 BSSID | 需要 App 授予定位权限并采集 Wi-Fi 信息；不同出口的设备只要连同一台路由器也能归到一起 |
| 出口 IP + 内网网段 + 网关 | 不需要额外权限；同一运营商 NAT 地址后面常有许多家庭都用 192.168.1.0/24，所以必须三者都相同 |

服务端引导探测：老设备申请挑战时，平台在响应里附上 `lanTargets`，即最近 2 小时同一局域网内其他 SDK 设备的内网地址（最多 32 个）。SDK 只探测其中**位于本机网段内**的地址：ICMP 可达性，以及 ADB 无线调试端口 5555，总耗时不超过 3 秒。不会扫描网段内的其他设备。

| 结果 | 规则 |
|---|---|
| 24 小时内同一局域网 ≥ 5 台手机 | `lan_device_cluster` 20 分 |
| 同网设备开放 ADB 无线调试（群控常用） | `lan_adb_peers` 30 分 |
| 同网设备可达 | 记为“同网设备探测”一致，确认确实在同一网络 |
| 网关可达但同网设备全部不可达 | 记为“疑似 AP 隔离”，不计分（酒店、公司网络也会隔离），但聚集规则照常生效 |

注意：

- 公司、学校、酒店等公共 Wi-Fi 下多台设备聚集是正常的，`lan_device_cluster` 只是线索，宜结合 `linked`、业务规则一起判断。
- 各手机分别用移动数据或独立代理时没有局域网可言，需要依靠出口、基站、开机时刻关联等其他规则。
- 隐私政策需写明：为安全风控，会采集设备内网地址，并检测同一局域网内其他已安装本 SDK 的设备是否可达。
- Android 正在逐步收紧应用访问局域网的权限，后续目标 API 版本可能需要申请局域网访问权限后才能探测；届时探测结果会显示为不可用，不影响其他规则。

## 6.2 基站库

平台使用 OpenCelliD 的中国（MCC 460）众包基站数据，约 21 万个基站，主要是 LTE 和 NR。基站坐标是众包测量的平均值，并不完整，所以：

- 库里查不到不算风险；样本少于 3 个的基站不参与距离比较。
- 只有注册中、两分钟内测得的基站参与比较，且需要 App 采集基站（需定位权限）。
- 数据每月自动更新一次，下载后先完整校验，通过才替换。

数据来源：OpenCelliD（opencellid.org），CC BY-SA 4.0。

## 6.3 稳定的 deviceId

每次安装都会生成新的 Keystore 设备密钥。新密钥登记时，平台在同一 App 已知的设备中查找同一台手机，找到就沿用原 deviceId 和设备档案，只记一把新密钥：

| 顺序 | 依据 | 说明 |
|---|---|---|
| 1 | ANDROID_ID（按 App 签名隔离） | 卸载重装不变，恢复出厂会变 |
| 2 | Widevine 设备 ID 的 SHA-256 | 多数机型卸载重装不变；SDK 只上报摘要 |
| 3 | 同一次开机且硬件参数一致 | 不依赖标识，适合关闭了标识采集的情况 |

- 防伪：标识相同但硬件（型号、存储容量、屏幕）不同时不会合并，并记 `device_identity_clone`（30 分）。
- 改机：靠另一个标识认出同一台设备、但 ANDROID_ID 或 DRM ID 变了，记 `device_identifier_changed`（20 分）。
- 24 小时内同一设备登记 ≥ 3 把新密钥，记 `frequent_reinstall`（20 分）。
- deviceId 仍按 App 区分，不同 App 之间用 linkId 关联。
- `DeviceTrust.Options` 的 `includeAndroidId` 同时控制 ANDROID_ID 和 Widevine ID 摘要；关闭后只能靠第 3 种方式认出重装。
- 只对 0.7.6 起的新登记生效；之前已经分裂的历史 deviceId 不会被合并。工作台设备详情“应用与签名”页可以看到每次登记的密钥和认出依据。

## 6.4 良好使用恢复

环境类、上下文类的软风险，会随设备的良好使用逐步减分；Root、调试、自动化等硬风险始终全额计分。

- 软风险
  - 网络类：机房出口、出口不在 SIM 所属地区、HTTP 代理、VPN、网络与定位地区不一致、基站与宽带出口地区不一致、SIM 与注册网络矛盾、移动数据出口运营商不符、疑似 AP 隔离。良好使用满 7 天后可全部免除。
  - 聚集类：同局域网设备、局域网设备聚集、同网设备开放 ADB、同基站设备聚集。最多减半，工作室设备养得再久也不会降到 0。
- 良好使用日：按北京时间的自然日计算。当天有上报，上报中没有硬风险，也没有业务规则命中、人工欺诈标记或支付拒付，这一天才算数。同一天上报多次只算 1 天；当天的上报只享受之前已积累天数的减免。
- 积累 N 天后，软风险减免 N/7，第 7 天封顶。30 天前的良好使用日不再计入。
- 清零：出现任何硬风险、业务规则命中、人工审核标记欺诈或支付拒付时，积累的天数清零，当天也不算良好使用日。
- 减免在每次上报时计算，记录在这份报告上。减免以 `good_standing`（负分）出现在 factors 里，verdict 返回 `recovery: {goodDays, discount}`；业务事件也按减免后的分数判定。
- 平台没有后台巡检任务，设备只要有上报就会刷新状态。建议 App 冷启动时登记一次，回到前台时如果距上次上报超过 30 分钟，再上报一次。

## 6.5 使用行为统计（行为画像）

SDK 在每次上报时附带上一次上报以来的使用统计 `behavior`，平台按设备累计成行为画像，在工作台设备详情的“行为画像”页查看。只上报统计值，不上报坐标、轨迹或页面内容。

| 统计 | 内容 |
|---|---|
| 会话 | 打开次数、在前台的时长、浏览页面数、打开时所在的小时 |
| 点击 | 次数、平均间隔与节奏波动、最集中位置占比、坐标完全重复比例、接触面积波动 |
| 滑动 | 次数、直线度、速度波动 |

接入：

- Android：会话和 Activity 切换由 SDK 自动统计；点击和滑动来自第 3 节已接入的 `TouchAudit.record(event)`。单 Activity 的 App（Fragment、Compose、Flutter 等）在页面切换时调用 `BehaviorAudit.screen()`。
- iOS：启动后调用 `DeviceTrust.attachTouchMonitor(to: window)`，页面切换时调用 `DeviceTrust.screen()`。监听不拦截、不延迟任何手势。

当前为观察阶段，行为统计不计分；积累真实数据校准后再上线“真人度”规则。

## 7. 其他语言示例

Go 可以直接使用 `pkg/businessguard`：

```go
guard := businessguard.Client{BaseURL: "https://devicetrust-sdk-api.lingzidev.com", AppID: appID, AppKey: appKey}
verdict, err := guard.Verdict(ctx, reportID, eventID, accountID)
if err != nil { return err }               // 原样记录错误，不当作“通过”
if verdict.RiskLevel == "high" || verdict.App.Signer == "mismatch" { /* 拒绝或加验证 */ }
```

Java（JDK 11+）：

```java
HttpRequest request = HttpRequest.newBuilder(URI.create(api + "/v1/verdicts"))
    .header("Authorization", "Bearer " + appKey)
    .header("Content-Type", "application/json")
    .POST(HttpRequest.BodyPublishers.ofString(
        "{\"appId\":\"" + appId + "\",\"reportId\":\"" + reportId +
        "\",\"eventId\":\"" + eventId + "\",\"accountId\":\"" + accountId + "\"}"))
    .build();
HttpResponse<String> response = HttpClient.newHttpClient().send(request, HttpResponse.BodyHandlers.ofString());
if (response.statusCode() != 200) throw new IllegalStateException(response.body());
```

Node.js（18+）：

```js
const response = await fetch(`${api}/v1/verdicts`, {
  method: 'POST',
  headers: { Authorization: `Bearer ${appKey}`, 'Content-Type': 'application/json' },
  body: JSON.stringify({ appId, reportId, eventId, accountId }),
})
if (!response.ok) throw new Error(`${response.status} ${await response.text()}`)
const verdict = await response.json()
```

请求失败时不要把设备当作“安全”处理，应按业务的失败策略拒绝或要求重试。

## 8. 规则代码

分值为试行值，会随样本校准。

| 代码 | 含义 | 分值 |
|---|---|---|
| boot_state_spoofed | 启动状态被篡改（多处读数矛盾） | 40 |
| bootloader_unlocked | Bootloader 已解锁 | 20 |
| root_properties / root_mounts | Root 框架属性 / Root 挂载痕迹 | 35 / 40 |
| selinux_domain | 应用不在正常的 SELinux 域 | 30 |
| build_tags_mismatch | 系统签名标记矛盾 | 25 |
| network_interface_mismatch | 声称的网络类型与实际网卡不符 | 30 |
| sim_network_mismatch | SIM 与注册网络矛盾 | 20–25 |
| cellular_ip_carrier_mismatch | 移动数据出口运营商与 SIM 不符 | 20 |
| hook_framework / hook_threads | Hook 框架痕迹 / 注入线程 | 40 / 30 |
| native_debugger / debugger | 调试器附加 | 25 / 15 |
| emulator_traits / emulator_hint / x86_runtime | 模拟器线索 | 35 / 20 / 15 |
| virtual_container / secondary_user | 多开容器 / 分身空间 | 30 / 5 |
| app_debuggable | 应用为可调试版本 | 30 |
| app_signature_mismatch | 上报签名与登记证书不符 | 40 |
| attested_app_mismatch | 硬件证明：包名或签名不符 | 60 |
| attestation_revoked | 硬件证明证书已吊销 | 40 |
| attested_boot_unlocked | 硬件证明：Bootloader 未锁定 | 25 |
| http_proxy / vpn / adb_enabled | 代理 / VPN / USB 调试 | 10 / 5 / 5 |
| risk_app_hook / risk_app_root | 安装 Hook 框架管理器（LSPosed、Xposed 等）/ Root 管理器（Magisk、KernelSU、APatch） | 35 / 30 |
| risk_app_virtual / risk_app_automation / risk_app_cheat | 多开与虚拟机 / 自动化脚本（Auto.js、按键精灵、触动精灵等）/ 改内存工具 | 25 |
| risk_app_mock_location / risk_app_capture | 虚拟定位 / 抓包工具 | 20 |
| risk_app_privilege / risk_app_remote_control | Shizuku / 远程控制应用 | 10 |
| java_hook_framework | 进程内可见 Xposed / LSPosed / Pine / SandHook 类或调用栈 | 40 |
| injected_code | 从 /data/local/tmp、memfd 或已删除文件加载的可执行代码 | 35 |
| frida_server | 本机端口响应 Frida 握手（任意端口） | 50 |
| frida_default_port / debug_server_port | Frida 默认端口 27042 / IDA 调试端口 23946 开放 | 30 |
| exposed_listening_ports | 本机有端口对局域网开放（远程控制、调试桥常见） | 15 |
| accessibility_automation | 第三方无障碍服务可模拟手势 | 20 |
| hidden_accessibility_client | 无障碍已开启但没有任何登记服务（UiAutomator、Appium 等 UI 自动化） | 25 |
| injected_touches | 触摸事件为注入的模拟点击（需接入 TouchAudit） | 30 |
| monkey_test | 系统处于 Monkey 测试模式 | 30 |
| vendor_packages_missing / foreign_vendor_packages | 品牌与厂商系统应用不符（改机）；仅对国内 SIM 或 IP 生效 | 25 |
| datacenter_egress | 出口 IP 属于云服务器或机房（代理、云手机） | 30 |
| ip_outside_sim_country | 大陆 SIM 未漫游，出口在境外或港澳台 | 20 |
| cell_operator_mismatch / cell_sim_country_mismatch | 注册基站与系统报告的运营商 / SIM 国家不符（运营商被篡改） | 25 / 20 |
| lan_device_cluster | 24 小时内同一局域网 ≥ 5 台手机 | 20 |
| lan_adb_peers | 同局域网设备开放 ADB 无线调试端口 5555 | 30 |
| linked_risk_elsewhere | 同一台手机在其他团队的应用中最近 30 天被评为高风险（该加分本身不会再传给其他团队） | 20 |
| good_standing | 良好使用恢复：软风险随良好使用天数减免（见 6.4），负分 | −(0–100) |
| device_identity_clone / device_identifier_changed / frequent_reinstall | 设备标识被复制到硬件不同的设备 / 同一设备的标识被修改 / 24 小时内重装 ≥ 3 次 | 30 / 20 / 20 |
| location_jump | 同一手机两次定位间的速度超过 900 km/h（且距离超过 100 km） | 25 |
| mock_location / cell_gps_mismatch / ip_gps_region_mismatch | 系统标记模拟定位 / 定位与注册基站相距超过 max(3 倍覆盖半径, 20 km) / 网络与定位区域不一致 | 20 / 25 / 10 |
| cell_identity_implausible | 国内 LTE/NR 注册基站不在基站库中，且编号像模拟器占位值（Cell ID < 65536，或 1234、5678、9999 这类数字） | 25 |
| cell_ip_region_mismatch | Wi-Fi 下注册基站所在省份与宽带出口省份不同（移动数据不比较：省际漫游从归属省出口） | 15 |
| cell_device_cluster | 1 小时内 ≥ 10 台手机注册在同一基站（插卡工作室） | 15 |
| 其他资源验真类 | 机型参数、内存、系统应用签名等矛盾 | — |

资源验真类（运营商、出口、基站、定位、厂商系统应用、局域网）合计最多计 50 分，避免单一数据源决定结论。
| 业务类 | multiple_accounts_24h、registration_device_cluster、campaign_*、payment_* 等 | 见 business-risk.md |

## 9. 错误码

| 状态 | 处理 |
|---|---|
| 400 | 请求格式或必填字段错误，查看 `error` |
| 401 | appKey 错误 |
| 403 | 报告属于其他应用或其他业务请求、设备密钥已停用、要求硬件证明但未通过 |
| 404 | 应用、报告或设备不存在 |
| 409 | 同一 eventId 被用于不同内容 |
| 410 | 挑战或报告已过期，让 App 重新采集 |

服务端的原始错误会原样返回。排查时请记录 eventId、reportId、时间和完整错误，不要附带 appKey。
