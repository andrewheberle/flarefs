## Scenario time changes

**Partial Linux results:** no times for gone, as a scenario that fails leaves none.

**No Windows scenario results:** its scenario job wrote none, so its times aren't compared or recorded in this run.

Each action is judged on its fastest measured run, against its last 10 runs on `main`: a change is a time more than 5% outside their range. An action with fewer runs is judged against its last: a change is 1.2 times slower or faster. An action whose time moved more than 10% from one of those runs to the next 3 times or more is too noisy to judge. The median and slowest run aren't judged.

### Slower

| Action | `main` last (ms) | `main` range (ms) | Fastest now (ms) | Median now (ms) | Slowest now (ms) | Ratio |
|-|-|-|-|-|-|-|
| `save/save` (Linux) | 110.0 | 100.0-110.0 | 200.0 | 200.0 | 200.0 | 1.82 |

<details>
<summary>Every Linux action, against `main` up to jjjjjjj</summary>

| Action | `main` last (ms) | `main` range (ms) | Fastest now (ms) | Median now (ms) | Slowest now (ms) | Ratio |
|-|-|-|-|-|-|-|
| `save/save` | 110.0 | 100.0-110.0 | 200.0 | 200.0 | 200.0 | **1.82** |
| `save/look` | 5.0 | 5.0 | 5.0 | 5.0 | 5.0 | 1.00 |
| `read/read` | 4000.0 | 4000.0 (2 runs) | 4000.0 | 4000.0 | 4000.0 | 1.00 |

</details>

