# Publish KV events with the vLLM adapter

Set `kvEventsConfig.engineType` to `vllm` when a model server or a sidecar
translates its cache events into the vLLM wire format.

## ZeroMQ transport

Publish three frames per batch: the UTF-8 topic, an eight-byte unsigned sequence
number in big-endian order, and the MessagePack payload. Advance the sequence
once per batch, starting at zero for an empty cache. With a per-pod subscription,
use `kv@<model-name>`; the subscription supplies the pod identity. A shared
socket uses `kv@<pod-id>@<model-name>`. Use the model name the router scores for
the request.

If replay is configured, accept the requested starting sequence on the replay
socket and return the original topic, sequence, and payload frames in order,
starting at that sequence. End the reply stream with a three-frame message whose
payload frame is empty. Keep the recent batches needed to recover from subscriber
gaps. See the [subscriber](../zmq_subscriber.go) for the replay and reset behavior.

## MessagePack payload

Encode a batch as `[timestamp, events, data_parallel_rank]`. Use Unix seconds
for the timestamp. Omit the rank or set it to nil for a single shard. Events are
arrays starting with their tag, or maps with the tag in `type`. For a text-only
publisher with one GPU tier, these array layouts cover the cache lifecycle:

| Tag | Fields after the tag, in order |
| --- | --- |
| `BlockStored` | `block_hashes`, `parent_block_hash`, `token_ids`, `block_size`, `lora_id`, `medium` |
| `BlockRemoved` | `block_hashes`, `medium` |
| `AllBlocksCleared` | No fields |

Use stable unsigned block hashes and nil for the first block's parent. Send token
IDs in block order and use the same tokenizer as the router, since the router
recomputes the request's prefix keys from those IDs. Use the same block hashes in
the matching removal event. In this example `block_size` counts tokens per block,
`lora_id` is nil, and `medium` is `GPU`. The
[decoder](vllm_msgpack.go) lists the wire fields for grouped and multimodal
events.

## Check a translator

The test replays four MessagePack payloads through the vLLM adapter and checks
what the index sees after each batch. The supplied files are synthetic. To run
the same check with your translator, feed it the following four events, capture
the third frame of each batch, and write the bytes to the named files. The test
supplies the topic, sequence, and pod identity.

| Payload file | Event to translate | Expected matching GPU blocks |
| --- | --- | --- |
| `store-root.msgpack` | Store hash 101 with tokens 11 and 12 and a nil parent | 1 |
| `store-child.msgpack` | Store hash 102 with tokens 13 and 14 and parent 101 | 2 |
| `remove-child.msgpack` | Remove hash 102 | 1 |
| `clear.msgpack` | Clear all blocks | 0 |

Use a block size of two tokens and emit one event per batch. Either supported tag
encoding works. From the router repository root, run:

```sh
LLMD_TRANSLATOR_FIXTURES=/absolute/path/to/captured/payloads \
  go test -race ./pkg/kvevents -run '^TestVLLMTranslatorConformance$' -count=1
```

Omit `LLMD_TRANSLATOR_FIXTURES` to use the supplied payloads. The test covers
payload decoding and the resulting index state. Transport and replay behavior
are covered by the subscriber tests.
