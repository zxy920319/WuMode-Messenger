# WuMode Messenger

**English** · [简体中文](README.zh-CN.md) · [Getting started](#getting-started) · [Website](https://wumode.com/)

**The communication layer of WuMode.**

WuMode Messenger delivers notifications from Hub and Home and keeps their state in sync across devices. It records each delivery attempt, handles retries and signals connected clients when something changes.

A reminder can reach a device before anyone acts on it. Messenger keeps delivery, the recipient’s response and the outcome reported by the originating service distinct, so you can tell what actually happened.

## About WuMode

**WuMode is a personal, model-independent AI operating environment.** Your knowledge, decisions, working methods, project history and ability to run tasks should stay with you when you change models, computers or conversations.

### Intelligence beyond the model

**The AI can change while your accumulated intelligence remains.** You can develop an idea with one agent, delegate work to another on your computer, review the result from your phone and save a lesson in Memory. Months later, a different model can pick up the work from the records you share.

| Principle | Meaning |
| --- | --- |
| **Models are replaceable** | Change providers while keeping your work. |
| **Roles persist** | The next agent can see its responsibilities and the criteria for success. |
| **Skills are versioned** | Save, test and refine working methods over time. |
| **Knowledge is shared within authorization** | Agents can reuse experience within the access you grant. |
| **Decisions are auditable** | Trace a decision back to its reasons, evidence and consequences. |
| **Autonomy is earned** | You decide what to delegate based on demonstrated performance. Agents cannot grant themselves more access. |

### Headless operation

WuMode is designed so authorized agents can discover capabilities, read context, act, track progress, recover from interruptions and verify results through supported APIs and command-line tools. Daily work should continue with the browser closed, without simulated clicks. You control access and can revoke it.

## Core capabilities

- **Notification routing.** Apply recipient and destination preferences to incoming notices.
- **Delivery history.** Track attempts and retries for each destination.
- **Device sync.** Use scoped MQTT signals to tell clients when to refresh their view.
- **Recovery.** Reconcile pending work after a connection drops and check for duplicate deliveries.

## Architecture

```mermaid
flowchart LR
    Hub[WuMode Hub] --> API[Notification API]
    Home[WuMode Home] --> API
    API --> DB[(SQLite)]
    DB --> Delivery[Delivery attempts]
    API --> Broker[MQTT broker]
    Broker --> Devices[Connected devices]
```

[Hub](https://github.com/zxy920319/WuMode-Hub/blob/main/api/README.md) owns the calendar, reminder rules, user sessions and notification settings. Home owns device actions and reports their results.

The Python service stores notices and attempts in SQLite. An MQTT signal prompts a client to read the current state. When an interface changes, test the event producer and the receiver together.

## Getting started

Use Python 3.11+, Node.js 22+ and Docker Compose. Activate a Python virtual environment in the repository root, then start the demo.

```sh
python -m pip install -r requirements.txt
npm ci
python -m examples.demo
```

Open the local address printed in the terminal. The demo runs without real home device credentials. Stop the demo before running the checks below.

```sh
python -m unittest discover -s test
npm test
python broker/verify.py
```

See the [service guide](SERVICE.md) for browser tests, TLS and deployment rehearsal requirements.

## WuMode Ecosystem

![Hub coordinates work across Deck, Client, Memory and Messenger](assets/wumode-ecosystem.svg)

| Component | Role | Responsibility |
| --- | --- | --- |
| [WuMode Hub](https://github.com/zxy920319/WuMode-Hub) | Coordination | Track projects, requirements, decisions and delivery evidence. |
| [WuMode Deck](https://github.com/zxy920319/WuMode-Deck) | Execution | Connect computers, local resources and AI agents. |
| [WuMode Client](https://github.com/zxy920319/WuMode-Cli) | Integration | Give agents a command-line interface and official Skills. |
| WuMode Memory | Knowledge | Preserve knowledge, experience and working methods. |
| **WuMode Messenger** | Communication | Deliver notifications and synchronize device state. |

---

**Documentation** · [Service API](SERVICE.md) · [MQTT topics and local lab](broker/README.md) · [Read-only display example](examples/badge.md) · [RP4 deployment and recovery](production/README.md)

**Operations.** Existing RP4 installations keep their deployment directories, Compose project, volumes, images, network aliases, MQTT topics and client IDs after the repository rename. Avoid reinitializing a working installation. Keep one active writer per sender.

**Design history** · [Implementation notes](IMPLEMENTATION.md) · [Original plan](PLAN.md)

First-party work in this version is available under the [MIT + No Capture License 1.1](LICENSE) (`LicenseRef-MITNC-1.1`), a source-available license. Third-party materials retain their own licenses. For earlier versions, see the license shipped with that version.
