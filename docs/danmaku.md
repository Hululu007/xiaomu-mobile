# 移动端弹幕点赞数

内置直连弹幕有正整数点赞数时，末尾显示 `♡ 1944`。屏蔽和合并按原文判断，重复弹幕取组内最高单条点赞数，如 `哈哈哈哈 ×5 ♡ 1024`。零赞、无效值和缺失值均省略，热度、权重和重复次数不作为点赞数。

爱奇艺读取压缩 XML 中的 `bulletInfo.likeCount`，芒果 TV 读取 `data.items[].up`，腾讯视频读取分段响应的 `barrage_list[].up_count`，优酷读取 `mopen.youku.danmu.list` 内层结果的 `data.result[].extFields.voteUp`。这四个平台沿用原弹幕请求。

哔哩哔哩直连从 XML 的 `p` 属性第 8 项提取弹幕 ID，按视频 CID 和弹幕 ID 批量匿名查询 [点赞统计](https://github.com/huang3292/bilibili-API-collect-save/blob/master/docs/danmaku/thumbup.md)（`api.bilibili.com/x/v2/dm/thumbup/stats`），按 ID 匹配 `data[id].likes`。每批最多 300 条，最多两批并发，整集补查最多等待 1 秒。失败或超时的弹幕照常显示原文。自定义服务和片源自带 XML 不触发补查。
