# WuMode Messenger

[English](README.md) · **简体中文** · [快速开始](#快速开始) · [官网](https://wumode.com/zh/)

**WuMode 的消息通信层。**

WuMode Messenger 投递来自 Hub 和 Home 的通知，让多台设备上的通知状态保持同步。它记录每次投递、处理失败重试，并在状态变化时通知已连接的客户端。

提醒送达设备时，用户可能还没有处理。Messenger 分别记录投递情况、接收者的响应和来源服务报告的执行结果，方便你看清事情进展到了哪一步。

## 关于 WuMode

**WuMode 是一个独立于特定 AI 模型的个人智能工作环境。** 无论更换模型、电脑，还是开启新对话，你的知识、决定、工作方法、项目历史和执行任务的能力都应当留在自己手中。

### 超越模型的智慧

**AI 可以更换，而你积累的智慧始终留存。** 你可以和一个 AI 完善想法，委派另一个 AI 在电脑上执行，用手机核对结果，再把经验存入 Memory。几个月后，即使换了模型，新的 AI 也能根据你分享的记录继续工作。

| 核心原则 | 含义 |
| --- | --- |
| **模型可替换** | 更换模型或服务提供方时，已有成果可以保留。 |
| **角色可延续** | 接手的 Agent 能知道自己负责什么，以及怎样才算完成。 |
| **技能有版本** | 有效的工作方法可以保存、测试并持续改进。 |
| **知识在授权内共享** | Agent 可以在你允许的范围内复用以往的经验。 |
| **关键决策可追溯** | 重要决定的原因、证据与后续影响有据可查。 |
| **自主权靠实证赢得** | 你根据实际表现决定委派范围，Agent 不能自行扩大权限。 |

### 无界面操作

WuMode 的设计目标是让获得授权的 Agent 通过正式 API 和命令行工具发现能力、读取上下文、执行操作、跟踪进度、恢复中断并验证结果。即使关掉浏览器，日常工作也应能继续，无需模拟点击。你可以管理和撤销授权。

## 核心能力

- **通知分发。** 根据接收者和目标设备的偏好分发通知。
- **投递历史。** 按目标记录每次投递与重试。
- **设备同步。** 通过限定范围的 MQTT 信号通知客户端刷新状态。
- **断线恢复。** 连接中断后核对待处理事项，检查重复投递。

## 系统架构

```mermaid
flowchart LR
    Hub[WuMode Hub] --> API[通知接口]
    Home[WuMode Home] --> API
    API --> DB[(SQLite)]
    DB --> Delivery[投递尝试]
    API --> Broker[MQTT 消息代理]
    Broker --> Devices[已连接设备]
```

[Hub](https://github.com/zxy920319/WuMode-Hub/blob/main/api/README.md) 管理日历、提醒规则、用户会话和通知设置。Home 负责执行设备操作并反馈结果。

Python 服务将通知和投递记录保存在 SQLite 中。客户端收到 MQTT 信号后读取当前状态。变更跨服务接口时，同时验证事件来源和接收端。

## 快速开始

准备 Python 3.11+、Node.js 22+ 和 Docker Compose。在仓库根目录激活 Python 虚拟环境，然后启动演示。

```sh
python -m pip install -r requirements.txt
npm ci
python -m examples.demo
```

打开终端打印的本机地址。演示无需真实家庭设备凭据。先停止演示，再运行以下检查。

```sh
python -m unittest discover -s test
npm test
python broker/verify.py
```

浏览器测试、TLS 和部署演练的环境要求见[服务指南](SERVICE.md)。

## WuMode 产品体系

![Hub 协调工作，连接 Deck、Client、Memory 和 Messenger](assets/wumode-ecosystem.svg)

| 组件 | 定位 | 职责 |
| --- | --- | --- |
| [WuMode Hub](https://github.com/zxy920319/WuMode-Hub) | 协作 | 管理项目、需求、决定与交付证据。 |
| [WuMode Deck](https://github.com/zxy920319/WuMode-Deck) | 执行 | 连接电脑、本地资源与 AI Agent。 |
| [WuMode Client](https://github.com/zxy920319/WuMode-Cli) | 接入 | 为 Agent 提供命令行接口和官方 Skills。 |
| WuMode Memory | 知识 | 保存知识、经验和工作方法。 |
| **WuMode Messenger** | 通信 | 投递通知并在设备间同步状态。 |

---

**文档** · [服务接口](SERVICE.md) · [MQTT 主题与本地实验](broker/README.md) · [只读圆屏示例](examples/badge.md) · [RP4 部署与恢复](production/README.md)

**运维说明。** 仓库更名后，现有 RP4 安装继续沿用原部署目录、Compose 项目、卷、镜像、网络别名、MQTT 主题和客户端标识。无需重新初始化。每个发送端只保留一个活跃写入者。

**设计历史** · [实施说明](IMPLEMENTATION.md) · [初始规划](PLAN.md)

本版本的第一方作品采用 [MIT + No Capture License 1.1](LICENSE)（`LicenseRef-MITNC-1.1`），属于源码可用许可。第三方材料保留各自许可，历史版本以随附许可为准。
