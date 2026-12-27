<!-- flarefs-bench compare -->
## Scenario time changes

Each action is judged on its fastest measured run, against its last 10 runs on `main`: a change is a time more than 5% outside their range. An action with fewer runs is judged against its last: a change is 1.2 times slower or faster. An action whose time moved more than 10% from one of those runs to the next 3 times or more is too noisy to judge. The median and slowest run aren't judged.

### Slower

| Action | `main` last (ms) | `main` range (ms) | Fastest now (ms) | Median now (ms) | Slowest now (ms) | Ratio |
|-|-|-|-|-|-|-|
| `save/look` (Linux) | 5.0 | 5.0 | 60.0 | 60.0 | 60.0 | 12.00 |
| `save/save` (Linux) | 110.0 | 100.0-110.0 | 120.0 | 120.0 | 120.0 | 1.09 |

### Faster

| Action | `main` last (ms) | `main` range (ms) | Fastest now (ms) | Median now (ms) | Slowest now (ms) | Ratio |
|-|-|-|-|-|-|-|
| `read/read` (Linux) | 4000.0 | 4000.0 (2 runs) | 3000.0 | 3000.0 | 3000.0 | 0.75 |
| `save/save` (Windows) | 309.0 | 300.0-309.0 | 280.0 | 280.0 | 280.0 | 0.91 |

