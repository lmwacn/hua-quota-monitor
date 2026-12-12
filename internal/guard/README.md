本目录摘自 [Magpie 的 AstrLink Guard 推理实现](https://github.com/yetone/magpie/tree/ba7358c3853514afc6f649ca913066d39b6d7696/internal/pii/guard)，沿用同目录的 MIT 许可证。版权所有 © 2026 yetone。

Tide 保留了模型解析、分词、CPU 推理和 amd64/arm64 向量内核，移除了与本功能无关的嵌入模型、CoreML、Level Zero 和磁盘映射缓存，适配 Go 1.23 的 WaitGroup。权重由用户启用模型后从 [QuantumNous/astrlink-guard](https://huggingface.co/QuantumNous/astrlink-guard) 下载，使用 Apache-2.0 许可证，未随本项目分发。
