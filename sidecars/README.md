# 本地推理 Sidecar 目录

按需放置独立隔离的本地语音推理服务（`stt-sherpa`、`smart-turn-v3`、`tts-qwen3-rocm`），每个子目录独立使用 `uv` 锁定 Python 3.12 依赖，由 Go 主控按需拉起与健康探活，不反向耦合主业务代码。
