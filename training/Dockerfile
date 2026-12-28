# Mini ML Platform 训练镜像
# 构建：docker build -t mini-ml-trainer:latest -f training/Dockerfile training/
# 加载到 kind：kind load docker-image mini-ml-trainer:latest --name mini-compute
FROM python:3.12-slim

ENV PIP_DISABLE_PIP_VERSION_CHECK=1 \
    PYTHONUNBUFFERED=1 \
    PIP_INDEX_URL=https://pypi.tuna.tsinghua.edu.cn/simple

# PyTorch CPU wheel（体积远小于 CUDA 版，适合本地 kind 学习环境）
RUN pip install --no-cache-dir \
    --index-url https://download.pytorch.org/whl/cpu \
    torch==2.5.1+cpu

# 训练脚本依赖：numpy / pyyaml / boto3(MinIO) / mlflow-skinny(实验追踪 + 模型注册客户端)
COPY requirements.txt /app/requirements.txt
RUN pip install --no-cache-dir -r /app/requirements.txt

COPY train.py ml_model.py ml_preprocess.py prepare_dataset.py config.example.yaml /app/
WORKDIR /app

ENTRYPOINT ["python", "/app/train.py"]
CMD ["--config", "/app/config.example.yaml"]
