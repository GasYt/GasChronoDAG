package kvcache

// radixBlockNode 表示压缩块级 Radix Prefix Tree 中的一个物理页块节点（对应 BlockSizeTokens 个连续词元）。
// 当节点被 LRU 驱逐时，其拓扑保留为非驻留幽灵节点（resident=false），用于精确取证 CACHE_EVICTION 根因。
type radixBlockNode struct {
	blockHash        uint64
	firstTokenText   string
	depth            int // 1-based 块深度；累计覆盖词元数 = depth * blockSize
	parent           *radixBlockNode
	children         map[uint64]*radixBlockNode
	resident         bool
	residentChildren int
	lastAccessTick   uint64
	createdStep      int
	evictedStep      int
}

// PrefixMatchResult 封装单次前缀树检索的驻留命中块数与幽灵（曾缓存但已被驱逐）匹配块数。
type PrefixMatchResult struct {
	ActiveBlocks  int
	ActiveTokens  int
	EvictedBlocks int
	EvictedTokens int
	EvictedAtStep int
}

// RadixTree 实现对标 SGLang RadixAttention / vLLM APC 的块对齐前缀树与叶子优先（Leaf-First）LRU 驱逐器。
type RadixTree struct {
	policy        BackendPolicy
	root          *radixBlockNode
	residentCount int
	evictionCount int
	clock         uint64
}

// NewRadixTree 根据给定后端策略初始化一棵空的块对齐 Radix Prefix Tree。
func NewRadixTree(policy BackendPolicy) *RadixTree {
	if policy.BlockSizeTokens <= 0 {
		policy.BlockSizeTokens = 16
	}
	if policy.MaxCachedBlocks <= 0 {
		policy.MaxCachedBlocks = 4096
	}
	return &RadixTree{
		policy: policy,
		root: &radixBlockNode{
			children: make(map[uint64]*radixBlockNode),
			resident: true,
		},
	}
}

// ResidentBlocks 返回当前显存池中驻留的物理 KV 块总数。
func (t *RadixTree) ResidentBlocks() int {
	return t.residentCount
}

// TotalEvictions 返回累计发生的 LRU 物理块驱逐次数。
func (t *RadixTree) TotalEvictions() int {
	return t.evictionCount
}

func (t *RadixTree) nextTick() uint64 {
	t.clock++
	return t.clock
}

// MatchPrefix 在 Radix 树中执行最长块对齐前缀匹配，并刷新命中路径的 LRU 访问时间戳。
// 若匹配路径延伸至曾驻留但已被 LRU 驱逐的幽灵节点，会同步记录 EvictedBlocks 以支持精确归因。
func (t *RadixTree) MatchPrefix(tokens []Token) PrefixMatchResult {
	blockSize := t.policy.BlockSizeTokens
	numFullBlocks := len(tokens) / blockSize
	if numFullBlocks == 0 {
		return PrefixMatchResult{}
	}

	cur := t.root
	activeBlocks := 0
	evictedBlocks := 0
	firstEvictedStep := 0
	brokenActive := false

	for b := 0; b < numFullBlocks; b++ {
		chunk := tokens[b*blockSize : (b+1)*blockSize]
		h := HashTokenBlock(chunk)
		child, ok := cur.children[h]
		if !ok || child.firstTokenText != chunk[0].Text {
			break
		}

		if !brokenActive && child.resident {
			activeBlocks++
			child.lastAccessTick = t.nextTick()
		} else {
			brokenActive = true
			if !child.resident && child.evictedStep > 0 {
				evictedBlocks++
				if firstEvictedStep == 0 {
					firstEvictedStep = child.evictedStep
				}
			}
		}
		cur = child
	}

	res := PrefixMatchResult{
		ActiveBlocks:  activeBlocks,
		ActiveTokens:  activeBlocks * blockSize,
		EvictedBlocks: evictedBlocks,
		EvictedTokens: evictedBlocks * blockSize,
		EvictedAtStep: firstEvictedStep,
	}

	// 若活跃命中词元未达到后端策略要求的最小前缀门槛，则后端拒绝启用缓存命中
	if res.ActiveTokens < t.policy.MinPrefixTokens {
		res.ActiveBlocks = 0
		res.ActiveTokens = 0
	}
	return res
}

// InsertPrefix 将满足最小前缀门槛的词元序列按块对齐粒度写入 Radix 树；
// 若驻留块总数超出策略显存池容量上限，则执行叶子优先（Leaf-First）LRU 驱逐。
func (t *RadixTree) InsertPrefix(tokens []Token, step int) int {
	if len(tokens) < t.policy.MinPrefixTokens {
		return 0
	}
	blockSize := t.policy.BlockSizeTokens
	numFullBlocks := len(tokens) / blockSize
	if numFullBlocks == 0 {
		return 0
	}

	cur := t.root
	protected := make(map[*radixBlockNode]struct{}, numFullBlocks)
	inserted := 0

	for b := 0; b < numFullBlocks; b++ {
		chunk := tokens[b*blockSize : (b+1)*blockSize]
		h := HashTokenBlock(chunk)
		child, ok := cur.children[h]
		if !ok {
			child = &radixBlockNode{
				blockHash:      h,
				firstTokenText: chunk[0].Text,
				depth:          b + 1,
				parent:         cur,
				children:       make(map[uint64]*radixBlockNode),
				resident:       true,
				lastAccessTick: t.nextTick(),
				createdStep:    step,
			}
			cur.children[h] = child
			cur.residentChildren++
			t.residentCount++
			inserted++
		} else {
			if !child.resident {
				child.resident = true
				child.evictedStep = 0
				cur.residentChildren++
				t.residentCount++
				inserted++
			}
			child.lastAccessTick = t.nextTick()
		}
		protected[child] = struct{}{}
		cur = child
	}

	t.evictIfNeeded(step, protected)
	return inserted
}

// evictIfNeeded 采用 SGLang RadixAttention 同款叶子优先（Leaf-First）LRU 算法回收溢出物理块：
// 始终优先驱逐无驻留子节点且最久未访问的叶子块，保证因果注意力前缀链的连续不悬空。
func (t *RadixTree) evictIfNeeded(step int, protected map[*radixBlockNode]struct{}) {
	for t.residentCount > t.policy.MaxCachedBlocks {
		victim := t.findLRULeaf(t.root, protected)
		if victim == nil {
			// 若所有候选均属于当前步刚插入的超长序列，则放宽保护约束驱逐最旧叶子
			victim = t.findLRULeaf(t.root, nil)
			if victim == nil {
				break
			}
		}
		victim.resident = false
		victim.evictedStep = step
		if victim.parent != nil && victim.parent.residentChildren > 0 {
			victim.parent.residentChildren--
		}
		t.residentCount--
		t.evictionCount++
	}
}

func (t *RadixTree) findLRULeaf(node *radixBlockNode, protected map[*radixBlockNode]struct{}) *radixBlockNode {
	var best *radixBlockNode
	var dfs func(cur *radixBlockNode)
	dfs = func(cur *radixBlockNode) {
		for _, child := range cur.children {
			if !child.resident {
				continue
			}
			if child.residentChildren == 0 {
				if protected != nil {
					if _, isProt := protected[child]; isProt {
						continue
					}
				}
				if best == nil || child.lastAccessTick < best.lastAccessTick ||
					(child.lastAccessTick == best.lastAccessTick && child.depth > best.depth) {
					best = child
				}
			} else {
				dfs(child)
			}
		}
	}
	dfs(node)
	return best
}
