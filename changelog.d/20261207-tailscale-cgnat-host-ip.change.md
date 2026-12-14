---
category: 功能修复
---

# 允许 Docker 实例使用 Tailscale/Headscale CGNAT 地址

## 变更

- `deploy/docker/manage.py` 的 `private_ipv4` 除 RFC1918 外，接受 RFC6598 `100.64.0.0/10`，用于 Tailscale、Headscale 等私有组网地址作为 `--host-ip`。
- 游戏端口仍只绑定显式指定的单个私网/CGNAT 地址；`--public-host` 继续要求公网 IPv4，7001/17002/18111 与数据库绑定不变。
- 更新 `deploy/docker/test_manage.py`，覆盖 `100.64.0.1`、`100.127.255.254` 接受及 `100.63.255.255`、`100.128.0.1` 拒绝。

## 验证

- `python3 -m unittest discover -s deploy/docker -p 'test_manage.py' -v`：18 项通过。
- 未执行真实 Tailscale/Headscale 组网或游戏客户端联机验收；使用前须在目标节点实际绑定并测试频道端口。
