# runtime-artifact-cleanup · 清理运行产物

此流程默认停用。启用前核对根 Scheme 的 runtime.artifactCleanup.retentionDays，检查运行日志的保留范围。流程依次分析、执行和报告清理结果。

## Go 基础表的相位移动

下表用于核对本次选中的定义。实例有独立版本时，按 Run 保存的表和实际回执判断。

| 当前相位 | 判断或信号 | 目标相位 |
| --- | --- | --- |
| Idle | advance | Analyzing |
| Analyzing | advance | Executing |
| Executing | advance | Reporting |
