/** agent 安装命令的可选参数（spec 0008），会追加在 `install.sh <地址> <密钥>` 之后 */
export interface InstallOptions {
  /** 使用内置 gost 引擎：--enable-gost */
  gost: boolean
  /** 优先使用 IPv6 注册：--prefer-ipv6 */
  preferIpv6: boolean
  /** 关闭 UDP 转发：--enable-udp=false */
  disableUdp: boolean
  /** 节点网络调优（BBR + TCP 窗口，spec 0010）：--tune-net，由安装脚本执行，不写进 agent 参数 */
  tuneNet: boolean
  /** 由 systemd 丢弃 agent 的标准输出和标准错误（spec 0023）：--no-log */
  noLog: boolean
  /** 安装指定 release（如 v1.2.0），空为 latest：--version */
  version: string
  /** 其他 agent 参数 */
  extra: string
}

export const defaultInstallOptions = (): InstallOptions => ({
  gost: false,
  preferIpv6: false,
  disableUdp: false,
  tuneNet: false,
  noLog: false,
  version: '',
  extra: '',
})

const VERSION_RE = /^v?[0-9A-Za-z._-]+$/
/** 地址与密钥已由命令前两个参数给出，其他参数里再写会冲突 */
const RESERVED_RE = /(^|\s)(-a|-k|--controller-addr|--node-key)(=|\s|$)/

export interface InstallArgs {
  /** 安装命令追加的参数 */
  install: string[]
  /** 升级命令追加的参数（升级保留现有 unit，只有 --version 与 --tune-net 有意义） */
  upgrade: string[]
  errors: string[]
}

export function buildInstallArgs(o: InstallOptions): InstallArgs {
  const errors: string[] = []
  const install: string[] = []
  const upgrade: string[] = []

  const version = o.version.trim()
  if (version) {
    if (VERSION_RE.test(version)) {
      install.push('--version', version)
      upgrade.push('--version', version)
    } else {
      errors.push(`版本号「${version}」不合法，应形如 v1.2.0`)
    }
  }
  if (o.gost) install.push('--enable-gost')
  if (o.preferIpv6) install.push('--prefer-ipv6')
  if (o.disableUdp) install.push('--enable-udp=false')
  if (o.tuneNet) {
    install.push('--tune-net')
    upgrade.push('--tune-net')
  }
  if (o.noLog) install.push('--no-log')

  const words = o.extra.trim().split(/\s+/)
  const agentArgs = words.filter(word => !/^--no-log(=|$)/.test(word))
  if (agentArgs.length !== words.length) errors.push('已忽略其他参数中的 --no-log，请使用「关闭日志」选项')
  const extra = agentArgs.join(' ')
  if (extra) {
    if (RESERVED_RE.test(extra)) errors.push('其他参数里不要再写 -a / -k，控制端地址和节点密钥已包含在命令中')
    else install.push(extra)
  }
  return { install, upgrade, errors }
}
