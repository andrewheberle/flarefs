<!-- flarefs-bench compare -->
## Scenario time changes

Each action is judged against its last 10 runs on `main`: a change is a time more than 5% outside their range. An action with fewer runs is judged against its last: a change is 1.2 times slower or faster, or 2 times for one marked noisy.

### Slower

| Action | `main` last (ms) | `main` range (ms) | Now (ms) | Ratio |
|-|-|-|-|-|
| `save/look` (Linux) | 5.0 | 5.0 | 60.0 | 12.00 |
| `save/save` (Linux) | 110.0 | 100.0–110.0 | 120.0 | 1.09 |

### Faster

| Action | `main` last (ms) | `main` range (ms) | Now (ms) | Ratio |
|-|-|-|-|-|
| `read/read` (Linux) | 4000.0 | 4000.0 (2 runs) | 1900.0 | 0.47 |
| `save/save` (Windows) | 309.0 | 300.0–309.0 | 280.0 | 0.91 |

