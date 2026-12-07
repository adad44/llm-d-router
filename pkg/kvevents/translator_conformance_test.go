/*
Copyright 2026 The llm-d Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package kvevents_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/llm-d/llm-d-router/pkg/kvcache"
	"github.com/llm-d/llm-d-router/pkg/kvcache/kvblock"
	"github.com/llm-d/llm-d-router/pkg/kvevents"
	"github.com/llm-d/llm-d-router/pkg/kvevents/engineadapter"
)

func TestVLLMTranslatorConformance(t *testing.T) {
	ctx := t.Context()
	const model = "translator-model"
	const pod = "translator-pod"

	fixtureDir := os.Getenv("LLMD_TRANSLATOR_FIXTURES")
	if fixtureDir == "" {
		fixtureDir = "testdata/vllm-translator"
	}
	fixtures, err := os.OpenRoot(fixtureDir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, fixtures.Close()) })

	tokenizer, err := kvblock.NewChunkedTokenDatabase(&kvblock.TokenProcessorConfig{
		BlockSizeTokens: 2,
		HashSeed:        "translator-test",
	})
	require.NoError(t, err)
	config, err := kvcache.NewDefaultConfig()
	require.NoError(t, err)
	indexer, err := kvcache.NewKVCacheIndexer(ctx, config, tokenizer)
	require.NoError(t, err)
	poolConfig := kvevents.DefaultConfig()
	poolConfig.Concurrency = 1
	adapter := engineadapter.NewVLLMAdapter()
	pool, err := kvevents.NewPool(poolConfig, indexer.KVBlockIndex(), tokenizer, adapter)
	require.NoError(t, err)
	defer pool.Shutdown(ctx)

	keys, err := tokenizer.TokensToKVBlockKeys(kvblock.EmptyBlockHash, []uint32{11, 12, 13, 14}, model, nil)
	require.NoError(t, err)

	steps := []struct {
		file   string
		blocks int
	}{
		{"store-root.msgpack", 1},
		{"store-child.msgpack", 2},
		{"remove-child.msgpack", 1},
		{"clear.msgpack", 0},
	}
	for seq, step := range steps {
		payload, err := fixtures.ReadFile(step.file)
		require.NoError(t, err, step.file)
		msg := &kvevents.RawMessage{
			Topic:          "kv@" + model,
			SourceEndpoint: pod,
			Sequence:       uint64(seq), // #nosec G115 -- four test steps
			Payload:        payload,
		}
		decodedPod, decodedModel, batch, err := adapter.ParseMessage(msg)
		require.NoError(t, err, step.file)
		require.Equal(t, pod, decodedPod, step.file)
		require.Equal(t, model, decodedModel, step.file)
		require.Empty(t, batch.SkippedTags, step.file)
		require.Len(t, batch.Events, 1, step.file)
		pool.ProcessRawMessageForTest(ctx, msg)

		matches, err := indexer.MatchBlockKeys(ctx, keys, nil)
		require.NoError(t, err, step.file)
		if step.blocks == 0 {
			require.Empty(t, matches, step.file)
			continue
		}
		require.Len(t, matches, 1, step.file)
		require.Equal(t, map[string]int{"gpu": step.blocks}, matches[pod].BlocksByTier, step.file)
	}
}
