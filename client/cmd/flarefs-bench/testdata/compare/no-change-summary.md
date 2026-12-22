## Scenario time changes

Each action is judged against its last 10 runs on `main`: a change is a time more than 5% outside their range. An action with fewer runs is judged against its last: a change is 1.2 times slower or faster. An action whose time moved more than 10% from one of those runs to the next 3 times or more is too noisy to judge.

No action's time changed.

<details>
<summary>Every Linux action, against `main` up to jjjjjjj</summary>

| Action | `main` last (ms) | `main` range (ms) | Now (ms) | Ratio |
|-|-|-|-|-|
| `save/save` | 110.0 | 100.0-110.0 | 105.0 | 0.95 |
| `save/look` | 5.0 | 5.0 | 5.0 | 1.00 |
| `read/read` | 4000.0 | 4000.0 (2 runs) | 4100.0 | 1.02 |
| `gone/gone` | - | - | 50.0 | new |

</details>

<details>
<summary>Every Windows action, against `main` up to jjjjjjj</summary>

| Action | `main` last (ms) | `main` range (ms) | Now (ms) | Ratio |
|-|-|-|-|-|
| `save/save` | 309.0 | 300.0-309.0 | 305.0 | 0.99 |
| `save/look` | 5.0 | 5.0 | 5.0 | 1.00 |
| `read/read` | 6000.0 | 4000.0-6000.0 | 4100.0 | 0.68, noisy |

</details>

