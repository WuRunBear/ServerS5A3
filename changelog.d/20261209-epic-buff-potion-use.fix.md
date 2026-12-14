---
category: 功能修复
---

# 史诗Buff药剂使用与深渊史诗倍率

## 变更

- 为两件已核对身份的「史诗Buff药剂」（`490005778` 30 分钟版、`490002458` 10 分钟版）增加专用 op44 事务：运行时 PVF 必须给出 `[expert town potion]`、不带 `[action type]`、路径/等级/`[cool time]`/`[stat change duration]`/可用地点逐项匹配白名单，否则照旧 fail-closed。
- 成功时在同一个角色资产事务里扣 1 件、记录限时 buff 与冷却，再回 op44 成功 ACK；任一写入失败都不扣道具。
- 30 分钟版按 5 倍、10 分钟版按 2 倍提高深渊史诗概率。这是本仓受控策略，不是厂商原生语义：PVF 没有倍率参数，10 分钟版的说明文字写了 2 倍，30 分钟版只写“增加”，倍率由操作员确定。倍率从服务端角色账本读取，客户端包字段不参与；结果封顶，异常大值封顶 ×10。
- 倍率同时作用于 Go 投骰路径的史诗窗口与稀有度阈值，以及官方客户端原生奖励路径的稀有度阈值；当稀有度 4 已经覆盖 100%（本服 PVF 就是如此）时改按命中概率放大，保证倍率真的生效。概率/稀有度投骰次数不增加。
- 通过原生 op174 道具效果投影显示剩余时间，登入、切图、到期都会重新投影并清理过期行。同一时间只保留一个史诗 buff：已有同级或更强时拒绝，更强的新药剂可以升级，不叠乘、不延长。
- 开关 `DNFBRIDGE_ITEM_EPIC_BUFF_POTION_USE`：默认启用；`legacy/off/0/false/disabled` 回退为改动前的 fail-closed，且已记录的 buff 不参与掉落。

## 验证

- 新增领域记账/过期/回退、op44 owner 成功与 15 类拒绝且资产不变、PVF 身份解析与改动段拒绝、倍率阈值与窗口封顶、随机流不变、原生路径史诗抽取提升、op174 投影与到期移除的回归。
- 用配套 `Script.pvf` 只读核对两件 ID 的路径、持续时间和 `[expert town potion]` 身份（`TestEpicDropBuffPotionRealPVF`）。
- `go test ./internal/modules/dnf/inventory ./internal/modules/dnf/alignedcmd ./internal/services/dnfbridge` 通过。未部署，游戏内验收仍待完成。
