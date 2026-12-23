# luci-app-atv-mdns-relay

> OpenWrt / ImmortalWrt LuCI app & lightweight mDNS relay for cross-subnet Apple TV Remote (Companion) and AirPlay discovery over WireGuard.

在 OpenWrt / ImmortalWrt 路由器上通过 **WireGuard 隧道**跨网段转发 Apple TV 的 mDNS 广播，让异地的 iPhone / iPad 可以直接发现家里的 Apple TV，同时支持 **遥控器（Companion）** 和 **AirPlay 投屏**，并提供原生中文 **LuCI 图形配置界面**。

## 特性

- **原生 LuCI 界面**：位于「服务 → Apple TV 跨网发现」，支持开关、角色切换、参数配置、实时状态显示和系统日志查看。
- **超轻量单二进制**：纯 Go 编写、零外部依赖、静态编译约 2.3 MB，运行时内存占用仅 **~3 MB**。
- **自动过滤 IPv6 `AAAA`**：剥离链路本地 `fe80::` 等在 IPv4 WireGuard 下不可达的 IPv6 地址，避免苹果设备连不上或超时。
- **精准定向转发**：仅转发指定 Apple TV 的响应，以及匹配 Apple TV 相关服务的查询，不把两地局域网的所有 mDNS 广播混在一起。
- **热缓存秒级发现**：发送端定时主动探测，接收端本地缓存最近响应，手机打开遥控器/投屏列表更快。
- **多架构支持**：GitHub Actions 自动构建 `arm64` / `amd64` / `armv7` / `mipsle` / `mips`。

## 工作原理

```text
Apple TV (e.g. 192.168.1.100)
   ▲  LAN mDNS (224.0.0.251:5353)
   ▼
Router A [source 模式]  (WireGuard 10.0.0.2)
   ║
   ║  WireGuard 隧道 (UDP 5354，单播点对点)
   ▼
Router B [client 模式]  (WireGuard 10.0.0.3)
   ▲  LAN mDNS (224.0.0.251:5353)
   ▼
iPhone / iPad (跨网遥控器 & AirPlay 投屏)
```

## 前置条件

1. 两台 OpenWrt / ImmortalWrt 路由器已通过 **WireGuard** 组网，两边 LAN 网段可以互相路由（例如 `192.168.1.0/24` <-> `192.168.2.0/24`）。
2. 防火墙放行 `wg0` 接口上的 UDP 端口（默认 `5354`）；通常将 `wg0` 加入 `lan` 区域即可。
3. 建议在路由器 A 的 DHCP 静态分配中为 Apple TV 绑定固定 IPv4 地址。

## 一键安装

在两台路由器 SSH 中执行：

```sh
wget -O - https://raw.githubusercontent.com/pr1smx/luci-app-atv-mdns-relay/main/scripts/install.sh | sh
```

*(如果路由器只有 `curl`，可改用：`curl -fsSL https://raw.githubusercontent.com/pr1smx/luci-app-atv-mdns-relay/main/scripts/install.sh | sh`)*

安装脚本会自动识别路由器 CPU 架构、从最新 Release 下载对应二进制和 LuCI 文件、清理 LuCI 缓存并重启 `rpcd`。如果已存在 `/etc/config/atv-mdns-relay`，升级时会保留原有配置。

## LuCI 配置方法

打开路由器后台：**服务 → Apple TV 跨网发现**

### 1. 发送端（Apple TV 所在路由器）
- **启用**：勾选
- **运行模式**：`发送端（Apple TV 所在路由器）`
- **局域网接口**：`br-lan`
- **Apple TV IPv4 地址**：填写 Apple TV 的固定局域网 IP（例如 `192.168.1.100`）
- **隧道监听端口**：`5354`
- **对端 WireGuard 地址**：填写另一台路由器的 **WireGuard 隧道 IP:端口**（例如 `10.0.0.3:5354`）

### 2. 接收端（iPhone / iPad 所在路由器）
- **启用**：勾选
- **运行模式**：`接收端（iPhone / iPad 所在路由器）`
- **局域网接口**：`br-lan`
- **隧道监听端口**：`5354`
- **对端 WireGuard 地址**：填写 Apple TV 所在路由器的 **WireGuard 隧道 IP:端口**（例如 `10.0.0.2:5354`）
- **转发服务关键词**：保持默认即可

> **重要提示**：「对端 WireGuard 地址」必须填写 WireGuard 隧道 IP（如 `10.0.0.x:5354`），不要填写 `192.168.x.1`，因为程序会校验对端来源 IP。

点击 **保存并应用** 后服务会自动重载。排查问题时可勾选「详细调试日志」，然后在页面底部点击「刷新日志」查看。

## 卸载

保留配置文件：

```sh
wget -O - https://raw.githubusercontent.com/pr1smx/luci-app-atv-mdns-relay/main/scripts/uninstall.sh | sh
```

连同配置文件一并删除：

```sh
wget -O - https://raw.githubusercontent.com/pr1smx/luci-app-atv-mdns-relay/main/scripts/uninstall.sh | sh -s -- --purge
```

## 手动编译

需要 Go 1.22+：

```sh
make build-all
```

产物输出在 `dist/` 目录下。

## License

[MIT](LICENSE)
