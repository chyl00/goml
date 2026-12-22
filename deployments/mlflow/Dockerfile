# MLflow Tracking Server 镜像
# 基于 python:3.12-slim 安装 MLflow + PostgreSQL 驱动 + S3(MinIO) 客户端
# 构建：docker compose -f deployments/docker-compose.yml build mlflow
FROM python:3.12-slim

ENV PIP_INDEX_URL=https://pypi.tuna.tsinghua.edu.cn/simple \
    PIP_DISABLE_PIP_VERSION_CHECK=1

RUN pip install --no-cache-dir \
    mlflow==2.17.2 \
    sqlalchemy==2.0.36 \
    psycopg2-binary==2.9.9 \
    boto3==1.35.36

EXPOSE 5000
ENTRYPOINT ["mlflow"]
CMD ["server", "--host=0.0.0.0", "--port=5000"]
