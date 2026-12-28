package logic

import (
	"errors"
	"testing"
)

func TestValidateTrainingConfigFinetuneTypesAndBounds(t *testing.T) {
	valid := []map[string]any{
		{"finetune_type": "full", "lr": 1e-4, "epochs": 3, "batch_size": 8},
		{"finetune_type": "SFT", "lr": 0.0002, "epochs": 2, "batch_size": 4},
		{"finetune_type": "lora", "lora_rank": 16, "lora_alpha": 32},
		{"finetune_type": "qlora", "lora_rank": 64, "lora_alpha": 128},
		{"finetune_type": "rlhf", "lr": 0.1},
	}
	for _, cfg := range valid {
		if err := validateTrainingConfig(cfg); err != nil {
			t.Errorf("config %+v should be valid, got %v", cfg, err)
		}
	}

	invalid := []map[string]any{
		{"finetune_type": "dpo"},
		{"finetune_type": "prefix-tuning"},
		{"lora_rank": 0},
		{"lora_rank": 2048},
		{"lora_alpha": -1},
		{"lr": 0},
		{"lr": 1.5},
		{"epochs": 0},
		{"batch_size": 0},
	}
	for _, cfg := range invalid {
		if err := validateTrainingConfig(cfg); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("config %+v want ErrInvalidArgument, got %v", cfg, err)
		}
	}
}
