---
name: drawio-xml
description: DrawPilot 的 Draw.io XML 约束与结构化 DiagramSpec/Patch 输出指南。
---

模型不得直接输出 `<mxfile>`、`mxCell` 或 XML 属性。先产生 `DiagramSpec` 或
`DiagramPatch`；由 `diagram.generate`、`diagram.apply_patch` 和
`diagram.validate` 工具完成确定性校验和 XML 渲染。

绘图节点 ID 必须稳定、边必须引用已有节点，所有尺寸为正数。对已有画布的修改
应优先产生最小补丁，避免重建未涉及的节点和连线。
