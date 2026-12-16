# 移动版发包

## 在 Mac 上复核真机包

从仓库根目录执行。MyGo 会替换 `dist/ios-arm64`，要保留旧包时请用新工作目录。下面用项目锁定的 Go 和 MyGo 临时编译 CLI，不改全局 Xcode 选择。

```sh
(
  set -eu
  export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
  export GOWORK=off GOTOOLCHAIN=go1.27.4
  tools=$(mktemp -d)
  trap 'rm -rf "$tools"' EXIT
  go mod download github.com/egoist/mygo
  src=$(go list -m -f '{{.Dir}}' github.com/egoist/mygo)
  (cd "$src" && go build -o "$tools/mygo" ./cmd/mygo)
  PATH="$tools:$PATH" sh scripts/mygo-ios.sh
)
```

产物在 `dist/ios-arm64/`，包括未签名真机 IPA 和只含该 IPA 的 `SHA256SUMS`。脚本给原生模块的 Xcode 构建传入 `scripts/ios-device.xcconfig`，关闭签名并补上播放器框架的查找路径。依据见[阶段 0 实包记录](phase0.md#ios-真机包复核)。免费账号安装和续签见[自签说明](ios-sideload.md)。

## 选定同一次构建

1. 发新版本前确认标签和草稿未占用，按 `x.y.z` 同步更新 `mygo.json` 的 `version` 与 `internal/app/service_update.go` 的 `Version`。每次重打都要重新实测。
2. 使用 main 推送或手动选定可信分支的 **Build mobile**。工作流只有读取权限，不创建 Release。Android 沿用仓库 secrets `ANDROID_KEYSTORE_B64`（固定发布签名，别名 `upload`）、`ANDROID_KEYSTORE_PASSWORD` 和可选的 `ANDROID_KEY_PASSWORD`。不需要 Apple 证书或描述文件。没有固定签名时仍有单平台测试包，debug APK 不进入发版组合。
3. 三个平台的附件名都带提交 SHA 和各自构建时的 `run_attempt`。只重跑失败任务时，组合任务按同一运行内上游任务输出的确切名称下载。例如第一次 Android 成功、第二次 iOS 真机成功，第二次组合就用第一次的 APK 和第二次的 IPA。
4. 若上游名称缺失、附件过期或最新尝试没有生成组合包（例如只重跑了模拟器），请在确认已配置发布签名后选择 **Re-run all jobs**，重新实测。不要改用旧组合包。
5. 确认整次运行成功，核对提交。只下载最新尝试的 **xiaomu-release-完整提交SHA-运行尝试次数** 到新目录，解压后应仅有 `xiaomu-<版本>.apk`、`xiaomu-<版本>.ipa` 和 `SHA256SUMS`。不要拼接分开下载的包。Android 更新会从 APK 同目录找 `SHA256SUMS`，每行是 SHA256、两个空格、文件名，不带目录。

```sh
# 在仓库根目录填入该次运行的信息，版本不带 v
run=运行ID
sha=完整40位提交SHA
version=版本号
tested=/绝对路径/该次组合的解压目录
(cd "$tested" && shasum -a 256 -c SHA256SUMS)
```

## 真机实测后才建草稿

保持三个原文件不变。记录运行 ID、提交、校验值、系统版本和结果。Android 核对发布证书指纹与旧版一致，实测安装、旧版覆盖升级、启动、播放和更新入口。iPhone 用免费账号自签、安装、启动、播放、续签并检查更新入口。任何一项未完成或失败都停止。

维护者确认上述结果后，用有该仓库发布权限的 GitHub CLI、jq 和 Bash 显式执行一次。脚本从指定运行重新下载，逐字节对照实测文件，遇到已有标签、Release 或草稿即停止。参数表示人工确认，脚本无法代替设备测试。

```sh
bash scripts/release-draft.sh --devices-tested "$run" "$sha" "$version" "$tested"
```

脚本只创建指向指定提交的 `v<版本>` 草稿。上传中断时先检查现有草稿，勿覆盖附件。公开前由维护者再次检查目标提交、标签、三份附件、校验值和真机记录，补充说明后另行手动发布。预发布也会被应用更新检查发现。
