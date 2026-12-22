# 模型定义独立成模块：MLflow PyTorch flavor 保存/加载时可按模块路径还原模型类
import torch.nn as nn


class MLP(nn.Module):
    """三层 MLP 分类器：输入特征 → hidden → hidden/2 → num_classes。"""

    def __init__(self, input_dim: int, num_classes: int = 10, hidden: int = 128):
        super().__init__()
        self.net = nn.Sequential(
            nn.Linear(input_dim, hidden),
            nn.ReLU(),
            nn.Linear(hidden, max(hidden // 2, 16)),
            nn.ReLU(),
            nn.Linear(max(hidden // 2, 16), num_classes),
        )

    def forward(self, x):
        return self.net(x)
