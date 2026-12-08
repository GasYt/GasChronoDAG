package kvcache

import (
	"math"
	"strings"

	"github.com/chronodag/chronodag/pkg/schema"
)

// BackendPolicy 描述特定大模型推理后端的 KV-Cache 物理块对齐、启用阈值、容量上限及计费/延迟模型。
type BackendPolicy struct {
	Name               string  `json:"name"`
	BlockSizeTokens    int     `json:"blockSizeTokens"`
	MinPrefixTokens    int     `json:"minPrefixTokens"`
	MaxCachedBlocks    int     `json:"maxCachedBlocks"`
	MaxBreakpoints     int     `json:"maxBreakpoints"`
	InputUSDPer1M      float64 `json:"inputUSDPer1M"`
	CacheReadUSDPer1M  float64 `json:"cacheReadUSDPer1M"`
	CacheWriteUSDPer1M float64 `json:"cacheWriteUSDPer1M"`
	PrefillTokensPerMs float64 `json:"prefillTokensPerMs"`
	BaseLatencyMs      float64 `json:"baseLatencyMs"`
}

// GetPolicy 返回指定后端名称的精确 KV-Cache 物理仿真策略（默认回退至 anthropic）。
func GetPolicy(backend string) BackendPolicy {
	switch strings.ToLower(strings.TrimSpace(backend)) {
	case schema.ProviderAnthropic:
		// Anthropic Claude Prompt Caching：最小 1024 Token 起步，128 Token 块对齐，
		// 缓存读取享 90% 折扣（$0.30/1M），缓存写入收 25% 附加费（$3.75/1M），最多 4 个断点窗口。
		return BackendPolicy{
			Name:               schema.ProviderAnthropic,
			BlockSizeTokens:    128,
			MinPrefixTokens:    1024,
			MaxCachedBlocks:    2048,
			MaxBreakpoints:     4,
			InputUSDPer1M:      3.00,
			CacheReadUSDPer1M:  0.30,
			CacheWriteUSDPer1M: 3.75,
			PrefillTokensPerMs: 16.0,
			BaseLatencyMs:      48.0,
		}
	case schema.ProviderOpenAI:
		// OpenAI Automatic Prefix Caching：最小 1024 Token 自动启用，按 128 Token 步长对齐，
		// 缓存读取享 50% 折扣（$1.25/1M），无写入附加费。
		return BackendPolicy{
			Name:               schema.ProviderOpenAI,
			BlockSizeTokens:    128,
			MinPrefixTokens:    1024,
			MaxCachedBlocks:    4096,
			MaxBreakpoints:     0,
			InputUSDPer1M:      2.50,
			CacheReadUSDPer1M:  1.25,
			CacheWriteUSDPer1M: 2.50,
			PrefillTokensPerMs: 22.0,
			BaseLatencyMs:      42.0,
		}
	case schema.ProviderGemini:
		// Gemini Implicit / Context Caching：最小 1024 Token 阈值，256 Token 粗粒度块对齐，
		// 缓存读取享 75% 折扣（$0.3125/1M）。
		return BackendPolicy{
			Name:               schema.ProviderGemini,
			BlockSizeTokens:    256,
			MinPrefixTokens:    1024,
			MaxCachedBlocks:    4096,
			MaxBreakpoints:     0,
			InputUSDPer1M:      1.25,
			CacheReadUSDPer1M:  0.3125,
			CacheWriteUSDPer1M: 1.25,
			PrefillTokensPerMs: 28.0,
			BaseLatencyMs:      38.0,
		}
	case schema.ProviderDeepSeek:
		// DeepSeek Context Caching：64 Token 细粒度物理块对齐与 64 Token 最小前缀门槛，
		// 缓存命中享 90% 折扣（$0.028/1M vs 普通输入 $0.28/1M），无写入附加费。
		return BackendPolicy{
			Name:               schema.ProviderDeepSeek,
			BlockSizeTokens:    64,
			MinPrefixTokens:    64,
			MaxCachedBlocks:    4096,
			MaxBreakpoints:     0,
			InputUSDPer1M:      0.28,
			CacheReadUSDPer1M:  0.028,
			CacheWriteUSDPer1M: 0.28,
			PrefillTokensPerMs: 24.0,
			BaseLatencyMs:      36.0,
		}
	case schema.ProviderVLLM:
		// vLLM PagedAttention Automatic Prefix Caching (APC)：16 Token 细粒度物理页块，
		// 16 Token 即可命中，但受本地单卡 GPU HBM 显存块池容量限制（默认 384 块 = 6144 Token），
		// 当多轮前缀频繁抖动产生大量死块时会真实触发 LRU 物理驱逐（CACHE_EVICTION）。
		return BackendPolicy{
			Name:               schema.ProviderVLLM,
			BlockSizeTokens:    16,
			MinPrefixTokens:    16,
			MaxCachedBlocks:    384,
			MaxBreakpoints:     0,
			InputUSDPer1M:      0.80,
			CacheReadUSDPer1M:  0.08,
			CacheWriteUSDPer1M: 0.80,
			PrefillTokensPerMs: 11.0,
			BaseLatencyMs:      18.0,
		}
	default:
		return GetPolicy(schema.ProviderAnthropic)
	}
}

// AllPolicies 返回全部五种标准后端策略列表，方便基准评测遍历。
func AllPolicies() []BackendPolicy {
	return []BackendPolicy{
		GetPolicy(schema.ProviderAnthropic),
		GetPolicy(schema.ProviderOpenAI),
		GetPolicy(schema.ProviderGemini),
		GetPolicy(schema.ProviderDeepSeek),
		GetPolicy(schema.ProviderVLLM),
	}
}

// ComputeStepCost 按策略费率计算单步请求的真实美元成本。
// 当总长度达到缓存门槛时，未命中的块对齐前缀部分按 CacheWrite 计费，尾部未对齐零头按普通 Input 计费。
func (p BackendPolicy) ComputeStepCost(totalTokens, hitTokens int) float64 {
	if totalTokens <= 0 {
		return 0
	}
	if hitTokens < 0 {
		hitTokens = 0
	}
	if hitTokens > totalTokens {
		hitTokens = totalTokens
	}
	missTokens := totalTokens - hitTokens

	hitCost := (float64(hitTokens) / 1_000_000.0) * p.CacheReadUSDPer1M
	if totalTokens < p.MinPrefixTokens || p.BlockSizeTokens <= 0 {
		missCost := (float64(missTokens) / 1_000_000.0) * p.InputUSDPer1M
		return roundFloat(hitCost+missCost, 8)
	}

	alignedTotal := (totalTokens / p.BlockSizeTokens) * p.BlockSizeTokens
	writeTokens := alignedTotal - hitTokens
	if writeTokens < 0 {
		writeTokens = 0
	}
	tailTokens := totalTokens - (hitTokens + writeTokens)
	if tailTokens < 0 {
		tailTokens = 0
	}

	writeCost := (float64(writeTokens) / 1_000_000.0) * p.CacheWriteUSDPer1M
	tailCost := (float64(tailTokens) / 1_000_000.0) * p.InputUSDPer1M
	return roundFloat(hitCost+writeCost+tailCost, 8)
}

// EstimateTTFTMs 估算单步首字延迟（Time-To-First-Token, 毫秒）。
// 命中 KV-Cache 的词元仅需极小显存页寻址开销（约 12 倍加速），未命中词元需执行完整 Prefill 矩阵计算。
func (p BackendPolicy) EstimateTTFTMs(hitTokens, missTokens int) float64 {
	rate := p.PrefillTokensPerMs
	if rate <= 0 {
		rate = 16.0
	}
	cachedPrefill := float64(hitTokens) / (rate * 12.0)
	missPrefill := float64(missTokens) / rate
	return roundFloat(p.BaseLatencyMs+cachedPrefill+missPrefill, 3)
}

// ExtraTTFTFromLostTokens 计算因前缀击穿损失的缓存词元所带来的额外 TTFT 毫秒惩罚。
func (p BackendPolicy) ExtraTTFTFromLostTokens(lostTokens int) float64 {
	if lostTokens <= 0 {
		return 0
	}
	rate := p.PrefillTokensPerMs
	if rate <= 0 {
		rate = 16.0
	}
	fullCompute := float64(lostTokens) / rate
	cachedLoad := float64(lostTokens) / (rate * 12.0)
	return roundFloat(math.Max(0, fullCompute-cachedLoad), 3)
}

func roundFloat(val float64, precision int) float64 {
	factor := math.Pow10(precision)
	return math.Round(val*factor) / factor
}
