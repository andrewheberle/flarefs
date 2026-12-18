window.BENCHMARK_DATA = {
  "lastUpdate": 1797574802890,
  "repoUrl": "https://github.com/andrewheberle/flarefs",
  "entries": {
    "scenarios-linux-steady": [
      {
        "commit": {
          "author": {
            "email": "andrewheberle@users.noreply.github.com",
            "name": "Andrew Heberle",
            "username": "andrewheberle"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "fa761596ed0d94b2dc3fcced1d9fcfb1730078ef",
          "message": "ci(client): compare scenario times with the latest main run (#473)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T13:57:11+08:00",
          "tree_id": "23220aea0b33ebb31f3afaeb9f00becb86f77753",
          "url": "https://github.com/andrewheberle/flarefs/commit/fa761596ed0d94b2dc3fcced1d9fcfb1730078ef"
        },
        "date": 1797574802092,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 541.5,
            "range": "p90 +2.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.1,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 55.1,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 163.3,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 107.4,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1003.1,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 492.6,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 548.4,
            "range": "p90 +2.1",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 492,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 230.8,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 222.5,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 650.2,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      }
    ],
    "scenarios-linux-noisy": [
      {
        "commit": {
          "author": {
            "email": "andrewheberle@users.noreply.github.com",
            "name": "Andrew Heberle",
            "username": "andrewheberle"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "fa761596ed0d94b2dc3fcced1d9fcfb1730078ef",
          "message": "ci(client): compare scenario times with the latest main run (#473)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T13:57:11+08:00",
          "tree_id": "23220aea0b33ebb31f3afaeb9f00becb86f77753",
          "url": "https://github.com/andrewheberle/flarefs/commit/fa761596ed0d94b2dc3fcced1d9fcfb1730078ef"
        },
        "date": 1797574802334,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4318.5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1199.6,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 219.3,
            "range": "p90 +2.6",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 71.6,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      }
    ],
    "scenarios-windows-steady": [
      {
        "commit": {
          "author": {
            "email": "andrewheberle@users.noreply.github.com",
            "name": "Andrew Heberle",
            "username": "andrewheberle"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "fa761596ed0d94b2dc3fcced1d9fcfb1730078ef",
          "message": "ci(client): compare scenario times with the latest main run (#473)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T13:57:11+08:00",
          "tree_id": "23220aea0b33ebb31f3afaeb9f00becb86f77753",
          "url": "https://github.com/andrewheberle/flarefs/commit/fa761596ed0d94b2dc3fcced1d9fcfb1730078ef"
        },
        "date": 1797574802590,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 497.9,
            "range": "p90 +2.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 220,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 110.7,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.5,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 220.2,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 56.7,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 109.2,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1035.9,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 611.7,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 57,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 671.2,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 57.3,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 611,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 240,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 348.8,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 619.5,
            "range": "p90 +4.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1124.9,
            "range": "p90 +13.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 226.8,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 226.3,
            "range": "p90 +1051.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 660.4,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      }
    ],
    "scenarios-windows-noisy": [
      {
        "commit": {
          "author": {
            "email": "andrewheberle@users.noreply.github.com",
            "name": "Andrew Heberle",
            "username": "andrewheberle"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "fa761596ed0d94b2dc3fcced1d9fcfb1730078ef",
          "message": "ci(client): compare scenario times with the latest main run (#473)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T13:57:11+08:00",
          "tree_id": "23220aea0b33ebb31f3afaeb9f00becb86f77753",
          "url": "https://github.com/andrewheberle/flarefs/commit/fa761596ed0d94b2dc3fcced1d9fcfb1730078ef"
        },
        "date": 1797574802837,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5095.4,
            "range": "p90 +62.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 109.3,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1220.4,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 346.5,
            "range": "p90 +183.9",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 137.6,
            "range": "p90 +114.2",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      }
    ]
  }
}