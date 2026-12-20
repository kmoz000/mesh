# Trained V2 replay on the root T2

On 29 November 2026 the host and root T2 replayed the first 30 JSONL lines from the 29 November relay field capture. The input comprised one header and 29 radio status records. The replay used the frozen [synthetic training bundle](evidence/v2-trained/synthetic.bundle) and Go 1.27.3. The root T2 verified the executable, trace and model digests inside a private tmpfs directory before execution. The target boot ID was `f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35`. The harness verified staging directory removal afterward.

| Compared output | Result |
| --- | --- |
| Feature and inference JSONL | All 7,846 bytes identical across 29 rows |
| Scored windows | 22, following seven warmup rows |
| Predicted class counts | Class 0 appeared 18 times, class 1 appeared 4 times, class 2 appeared 0 times |
| Replay summary | Byte-identical, zero counter resets and zero window gaps |

| SHA-256 provenance | Digest |
| --- | --- |
| Relay trace prefix | `fb10d9722841b93b96173c566b06626fd275d5d179443796bc380499404367eb` |
| Synthetic model bundle | `7c39c50f96254c9d0a80261172634cf07d15a0158dcfb5ee06aa19c8b876eff4` |
| Target ARM64 replay binary | `35cf04ca7cf5834d4098912bed7b615a44b5f7d2c1f9391377ed7da54150cae4` |
| Feature and inference JSONL | `19a36debc7698787579b67d17bd423c1ce197961ae5e3da1109b2f4181cff25c` |
| Replay summary | `0a24dc729b4c75cd3da4452a968c6403bccc7c3600fe51ad1c301e99173400ed` |

This establishes offline inference parity on recorded relay samples. Live root RF prediction, outcome labels, field accuracy and radio decisions remain outside this measurement.
