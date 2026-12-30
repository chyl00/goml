# Mini ML Platform 训练镜像（CPU 版标签：mini-ml-trainer:cpu）
# 构建：docker build -t mini-ml-trainer:cpu -f training/Dockerfile training/
# GPU 训练请构建并使用 training/Dockerfile.gpu（mini-ml-trainer:gpu）；
# 平台默认训练镜像为 CPU 版，申请 GPU 时需显式选择 GPU 镜像。
FROM python:3.12-slim

ENV PIP_DISABLE_PIP_VERSION_CHECK=1 \
    PYTHONUNBUFFERED=1 \
    PIP_INDEX_URL=https://pypi.tuna.tsinghua.edu.cn/simple

# PyTorch CPU wheel（体积远小于 CUDA 版）
RUN pip install --no-cache-dir \
    --index-url https://download.pytorch.org/whl/cpu \
    torch==2.5.1+cpu

# 训练脚本依赖：numpy / pyyaml / boto3(MinIO) / mlflow(实验追踪 + 模型注册客户端，完整版提供 pytorch flavor)
COPY requirements.txt /app/requirements.txt
RUN pip install --no-cache-dir -r /app/requirements.txt

COPY train.py ml_model.py ml_preprocess.py prepare_dataset.py config.example.yaml /app/
WORKDIR /app

ENTRYPOINT ["python", "/app/train.py"]
CMD ["--config", "/app/config.example.yaml"]
