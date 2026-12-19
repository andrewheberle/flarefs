window.BENCHMARK_DATA = {
  "lastUpdate": 1797717499395,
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
          "id": "b237787cde0f79b195a373f50bd388bf0139725b",
          "message": "test(client): draw the integration proxy's delays with jitter (#397)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T03:04:14Z",
          "tree_id": "d3feadd641fe2d5ab251e51be90f4cb9ea43c911",
          "url": "https://github.com/andrewheberle/flarefs/commit/b237787cde0f79b195a373f50bd388bf0139725b"
        },
        "date": 1797303859000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 541.6,
            "range": "p90 +1.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.2,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.1,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 163.2,
            "range": "p90 +0.3",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 107.6,
            "range": "p90 +0.9",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1002.2,
            "range": "p90 +2.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 490.8,
            "range": "p90 +2.5",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 548.6,
            "range": "p90 +1.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 491.9,
            "range": "p90 +1.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 230.4,
            "range": "p90 +1.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 221.6,
            "range": "p90 +0.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 648,
            "range": "p90 +0.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "72304b12a9139e49e1c210574929d7c0e1711bf1",
          "message": "docs: describe FlareFS as a beta in the README's status (#398)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T03:09:19Z",
          "tree_id": "501138a303d4a4f471859238f61c69145ff5e25c",
          "url": "https://github.com/andrewheberle/flarefs/commit/72304b12a9139e49e1c210574929d7c0e1711bf1"
        },
        "date": 1797304162000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 543.1,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.5,
            "range": "p90 +1.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.3,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 163.8,
            "range": "p90 +1.0",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108,
            "range": "p90 +1.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1008.2,
            "range": "p90 +1.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 493.6,
            "range": "p90 +0.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 549.5,
            "range": "p90 +3.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 493.4,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231.6,
            "range": "p90 +0.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 226.5,
            "range": "p90 +1.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 649.4,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "753265d9557dab7104c9a2ced686fef24ad81eee",
          "message": "chore(deps): update dependency typescript-eslint to v8.76.0 (#392)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-15T04:00:13Z",
          "tree_id": "b8bdfcb3737d9c637715182d87024c3b2e5ae5e4",
          "url": "https://github.com/andrewheberle/flarefs/commit/753265d9557dab7104c9a2ced686fef24ad81eee"
        },
        "date": 1797307217000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 542.8,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.9,
            "range": "p90 +1.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.5,
            "range": "p90 +2.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 164.4,
            "range": "p90 +0.5",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 107.8,
            "range": "p90 +1.2",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.4",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1008.6,
            "range": "p90 +0.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 493.3,
            "range": "p90 +2.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 552,
            "range": "p90 +0.7",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 492.9,
            "range": "p90 +1.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231.5,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 226.2,
            "range": "p90 +2.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 650.8,
            "range": "p90 +3.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "460c13a20e71d4403dceb8d3d2286b30f5972368",
          "message": "feat(server): give a Volume a size, and count and push its Used space (#399)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T04:33:58Z",
          "tree_id": "70975ac6573ee5edce1012722ca0e16eb6a5cfe0",
          "url": "https://github.com/andrewheberle/flarefs/commit/460c13a20e71d4403dceb8d3d2286b30f5972368"
        },
        "date": 1797309242000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 542.3,
            "range": "p90 +88.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.1,
            "range": "p90 +12.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.5,
            "range": "p90 +10.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 162.8,
            "range": "p90 +0.5",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 107.7,
            "range": "p90 +1.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1003.7,
            "range": "p90 +1.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 492.7,
            "range": "p90 +3.7",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 549.4,
            "range": "p90 +0.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 493.1,
            "range": "p90 +60.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 230.6,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 224.2,
            "range": "p90 +2.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 647.8,
            "range": "p90 +0.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "22bd00f245a2b756fa21ceb746b05a56843d6eb8",
          "message": "docs: describe FlareFS as a multi-user file system on Workers, Durable Objects and R2 (#401)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T07:29:45Z",
          "tree_id": "0c6323aa6667e351de384a4bbb13fc9a42cb04ed",
          "url": "https://github.com/andrewheberle/flarefs/commit/22bd00f245a2b756fa21ceb746b05a56843d6eb8"
        },
        "date": 1797319788000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 543.3,
            "range": "p90 +1.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.7,
            "range": "p90 +0.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.9,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 164.3,
            "range": "p90 +2.9",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.3,
            "range": "p90 +1.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1009.7,
            "range": "p90 +2.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 492.8,
            "range": "p90 +0.7",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 551.8,
            "range": "p90 +1.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +1.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 493,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231.1,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 227.4,
            "range": "p90 +1.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 647.3,
            "range": "p90 +0.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "a6efffd082a061836aa4e95ee6915d5455e349b4",
          "message": "feat(client): show a Volume's free space and refuse growth past its size (#400)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T07:32:07Z",
          "tree_id": "7bac39b315f60bb1f35a668bd5ada4081a51d203",
          "url": "https://github.com/andrewheberle/flarefs/commit/a6efffd082a061836aa4e95ee6915d5455e349b4"
        },
        "date": 1797319931000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 542.9,
            "range": "p90 +12.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55,
            "range": "p90 +9.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.3,
            "range": "p90 +3.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 162.5,
            "range": "p90 +1.4",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 107.5,
            "range": "p90 +0.9",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1003.2,
            "range": "p90 +0.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 491.4,
            "range": "p90 +1.7",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 549.5,
            "range": "p90 +1.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 492.9,
            "range": "p90 +4.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231,
            "range": "p90 +1.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 235.7,
            "range": "p90 +158.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 648.6,
            "range": "p90 +2.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "339930010+shrew-releaser[bot]@users.noreply.github.com",
            "name": "shrew-releaser[bot]",
            "username": "shrew-releaser[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "bc41022d97b3cbcaa454b60b32f2ed7072ee926d",
          "message": "chore(release): v0.6.0 (#374)\n\nCo-authored-by: shrew-releaser[bot] <339930010+shrew-releaser[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-15T08:14:10Z",
          "tree_id": "bc8a3196aa51485102b87e22a52bf36892cf2516",
          "url": "https://github.com/andrewheberle/flarefs/commit/bc41022d97b3cbcaa454b60b32f2ed7072ee926d"
        },
        "date": 1797322453000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 542.1,
            "range": "p90 +63.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.1,
            "range": "p90 +3.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.1,
            "range": "p90 +3.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 164.1,
            "range": "p90 +0.9",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 107.5,
            "range": "p90 +1.2",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1004.4,
            "range": "p90 +0.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 491.5,
            "range": "p90 +2.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.5",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 548.4,
            "range": "p90 +1.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 493,
            "range": "p90 +1.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231,
            "range": "p90 +0.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 224.7,
            "range": "p90 +0.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 647.3,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "8770812b7444766152687ecfbc710dff39fffe82",
          "message": "test(client): run pjdfstest against a mount in the posix job (#408)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T12:03:54Z",
          "tree_id": "08ee0f862d3cf20bd705bd11d76ae165e869c62e",
          "url": "https://github.com/andrewheberle/flarefs/commit/8770812b7444766152687ecfbc710dff39fffe82"
        },
        "date": 1797336238000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 542.8,
            "range": "p90 +69.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 56,
            "range": "p90 +40.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.1,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 163,
            "range": "p90 +1.3",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 107.5,
            "range": "p90 +0.8",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1005.5,
            "range": "p90 +0.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 493,
            "range": "p90 +0.8",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 550.8,
            "range": "p90 +28.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 492.5,
            "range": "p90 +31.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 230.8,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 226.4,
            "range": "p90 +2.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 648.6,
            "range": "p90 +0.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "b48fed8fcb641ad95cf9e754fee65d3e8c184c06",
          "message": "chore(deps): update dependency vite to v8.4.4 (#410)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-15T13:20:42Z",
          "tree_id": "6df2db25b478b0d914cd20594bcac4f3b121ce2b",
          "url": "https://github.com/andrewheberle/flarefs/commit/b48fed8fcb641ad95cf9e754fee65d3e8c184c06"
        },
        "date": 1797340845000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 542.4,
            "range": "p90 +1.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.2,
            "range": "p90 +1.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.1,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 163.9,
            "range": "p90 +1.3",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 107.9,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1006.7,
            "range": "p90 +3.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 493.2,
            "range": "p90 +0.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 549.6,
            "range": "p90 +1.8",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 493.2,
            "range": "p90 +2.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231.4,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 227.9,
            "range": "p90 +2.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 648.5,
            "range": "p90 +1.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "a21165430d252adce853b53c710b5197043d392d",
          "message": "fix(client): keep an allocation size asked for on Windows (#412)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T14:27:56Z",
          "tree_id": "358dd9199b4b6753d0f91c1384d7aa6ea89583dd",
          "url": "https://github.com/andrewheberle/flarefs/commit/a21165430d252adce853b53c710b5197043d392d"
        },
        "date": 1797344880000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 543.4,
            "range": "p90 +5.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 56,
            "range": "p90 +0.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.9,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 164.1,
            "range": "p90 +1.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.3,
            "range": "p90 +1.3",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1007,
            "range": "p90 +1.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 493.5,
            "range": "p90 +1.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 553.6,
            "range": "p90 +2.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 493.7,
            "range": "p90 +1.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231.8,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 225.4,
            "range": "p90 +0.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 649.5,
            "range": "p90 +0.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "2c1b23b2d113b5844f8df97f1b63734cd0300739",
          "message": "docs: a Session renews its sign-in in place (ADR 0041) (#415)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T00:40:21Z",
          "tree_id": "e4c3a8c1c64f8968fe7e3ea189c007ca8294c130",
          "url": "https://github.com/andrewheberle/flarefs/commit/2c1b23b2d113b5844f8df97f1b63734cd0300739"
        },
        "date": 1797381624000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 542.5,
            "range": "p90 +1.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.3,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.5,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 163.6,
            "range": "p90 +1.2",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 107.6,
            "range": "p90 +1.2",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1004.6,
            "range": "p90 +0.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 492.5,
            "range": "p90 +0.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 549.6,
            "range": "p90 +0.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 492.5,
            "range": "p90 +1.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 232,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 223.5,
            "range": "p90 +2.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 649.3,
            "range": "p90 +0.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "f96115ab0c82c03ff4f37fa8272c3627295a9e5f",
          "message": "chore(docs): change whats allowed for PR descriptions (#419)",
          "timestamp": "2026-12-16T01:20:18Z",
          "tree_id": "4039c1f1d063e3d7a84dd3b518944acc57a59ab5",
          "url": "https://github.com/andrewheberle/flarefs/commit/f96115ab0c82c03ff4f37fa8272c3627295a9e5f"
        },
        "date": 1797384021000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 542.1,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.1,
            "range": "p90 +18.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.2,
            "range": "p90 +28.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 163.3,
            "range": "p90 +1.5",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.4",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.4,
            "range": "p90 +0.7",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1006.6,
            "range": "p90 +4.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 490.4,
            "range": "p90 +0.6",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 549.4,
            "range": "p90 +2.5",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.6",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 492.3,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 227.1,
            "range": "p90 +0.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 647.9,
            "range": "p90 +0.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "0649cb7328026a578928d809cba41e1ab08f151c",
          "message": "docs: a file has one name (ADR 0042) (#422)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T01:58:10Z",
          "tree_id": "e08b4aaa48d2ea98bb086f848afd8004c4a5e22b",
          "url": "https://github.com/andrewheberle/flarefs/commit/0649cb7328026a578928d809cba41e1ab08f151c"
        },
        "date": 1797386293000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 541.1,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.1,
            "range": "p90 +0.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55,
            "range": "p90 +0.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 162.3,
            "range": "p90 +0.7",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.5",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 107.1,
            "range": "p90 +0.4",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1002.1,
            "range": "p90 +1.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 491.7,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 548.8,
            "range": "p90 +0.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.7",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 492.6,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231.5,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 220.2,
            "range": "p90 +2.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 647.6,
            "range": "p90 +2.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "8e404fff2cfbf6bb964e9956d459e8d0b9e3723e",
          "message": "chore: add runing file (#418)",
          "timestamp": "2026-12-16T02:19:28Z",
          "tree_id": "e3d861dd1026550b2b964f60a1e2680540fd7bc5",
          "url": "https://github.com/andrewheberle/flarefs/commit/8e404fff2cfbf6bb964e9956d459e8d0b9e3723e"
        },
        "date": 1797387574000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 542.5,
            "range": "p90 +2.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.3,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.3,
            "range": "p90 +1.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 163.5,
            "range": "p90 +0.8",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 107.6,
            "range": "p90 +0.2",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1006.9,
            "range": "p90 +1.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 492,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.7",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 550.5,
            "range": "p90 +1.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 492.8,
            "range": "p90 +1.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231.2,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 227.4,
            "range": "p90 +0.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 649.1,
            "range": "p90 +1.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "466ec088c93793e6c29e35e13b5fa0f350d69aab",
          "message": "feat(web): leave hidden files and dotfiles out of listings (#423)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T02:27:00Z",
          "tree_id": "c8e78756345caea618d86ed27f8b77eef04751d0",
          "url": "https://github.com/andrewheberle/flarefs/commit/466ec088c93793e6c29e35e13b5fa0f350d69aab"
        },
        "date": 1797388024000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 543.3,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.9,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.9,
            "range": "p90 +2.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 164.3,
            "range": "p90 +0.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.4,
            "range": "p90 +0.8",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1007.7,
            "range": "p90 +2.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 494.1,
            "range": "p90 +0.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 552,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 494.1,
            "range": "p90 +2.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231.4,
            "range": "p90 +1.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 226,
            "range": "p90 +1.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 650.4,
            "range": "p90 +2.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "2e5d71c4df2f8547b37e602ff5e9bc1d13ee41ab",
          "message": "feat(client): show dotfiles as hidden on Windows (#424)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T05:55:01Z",
          "tree_id": "87b593db0ae59cde4ffc7efb043e1e07ccc2c3f6",
          "url": "https://github.com/andrewheberle/flarefs/commit/2e5d71c4df2f8547b37e602ff5e9bc1d13ee41ab"
        },
        "date": 1797400504000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 543.9,
            "range": "p90 +1.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.9,
            "range": "p90 +0.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.7,
            "range": "p90 +1.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 164.4,
            "range": "p90 +0.3",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.2,
            "range": "p90 +0.9",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1011,
            "range": "p90 +0.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 493.2,
            "range": "p90 +0.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 551.9,
            "range": "p90 +1.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 493.3,
            "range": "p90 +2.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231.6,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 226,
            "range": "p90 +1.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 649.9,
            "range": "p90 +6.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "6f69748054fcdc37a0ac1a3ec43294c533a8427e",
          "message": "ci: save a core dump when stress-ng crashes (#425)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T06:37:48Z",
          "tree_id": "f1eef79f829d9af4a08a13c550db81e185a7a3e0",
          "url": "https://github.com/andrewheberle/flarefs/commit/6f69748054fcdc37a0ac1a3ec43294c533a8427e"
        },
        "date": 1797403072000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 543.6,
            "range": "p90 +2.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 56,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 56,
            "range": "p90 +1.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 163.8,
            "range": "p90 +0.2",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 107.8,
            "range": "p90 +1.3",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1004,
            "range": "p90 +5.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 493.9,
            "range": "p90 +0.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 555,
            "range": "p90 +1.8",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +1.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 493.8,
            "range": "p90 +1.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231.6,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 227.5,
            "range": "p90 +64.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 654.5,
            "range": "p90 +48.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "1dfd1c22add721526cb1c3c379e376fb6aa8085c",
          "message": "test(client): run stress-ng's fstat and fpunch against a mount (#426)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T07:11:16Z",
          "tree_id": "faf0e94c5a5900557795cbcf8a81864ef18ece2f",
          "url": "https://github.com/andrewheberle/flarefs/commit/1dfd1c22add721526cb1c3c379e376fb6aa8085c"
        },
        "date": 1797405080000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 542.6,
            "range": "p90 +3.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.3,
            "range": "p90 +0.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.2,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 164.2,
            "range": "p90 +0.3",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 107.7,
            "range": "p90 +0.9",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1005.4,
            "range": "p90 +1.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 493.7,
            "range": "p90 +1.5",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.5",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 550.8,
            "range": "p90 +4.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 493.2,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 229.6,
            "range": "p90 +1.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 649.3,
            "range": "p90 +1.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "59a9473b7d3d066034e30c693d09edcbc453159c",
          "message": "fix(client): keep a file usable on Linux after it's unlinked while open (#427)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T09:17:21Z",
          "tree_id": "f0b71ea1de44334ed8f1964a675d670432f4adb7",
          "url": "https://github.com/andrewheberle/flarefs/commit/59a9473b7d3d066034e30c693d09edcbc453159c"
        },
        "date": 1797412645000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 542.6,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.4,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.4,
            "range": "p90 +1.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 163.8,
            "range": "p90 +1.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.3,
            "range": "p90 +0.8",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.6",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1006.5,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 493.6,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.5",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 549.9,
            "range": "p90 +1.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 492.1,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231.7,
            "range": "p90 +1.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 223.3,
            "range": "p90 +0.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 649.7,
            "range": "p90 +1.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "982f7e4bf8233549f778f580e3ce5fe4b9a3ad82",
          "message": "test(server): budget what a large file's Commit costs (#430)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T10:44:34Z",
          "tree_id": "267801b41ce33f9ecc97712eb3d8799a3504a914",
          "url": "https://github.com/andrewheberle/flarefs/commit/982f7e4bf8233549f778f580e3ce5fe4b9a3ad82"
        },
        "date": 1797417878000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 541.7,
            "range": "p90 +1.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.2,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.1,
            "range": "p90 +2.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 163.1,
            "range": "p90 +1.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 107.6,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1007.2,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 491.8,
            "range": "p90 +0.7",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 551.4,
            "range": "p90 +1.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.7",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 493.9,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231.4,
            "range": "p90 +0.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 228.7,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 647.7,
            "range": "p90 +2.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "28958e0ee19afed1320686ccfed06d9245981026",
          "message": "ci: stop the chown stressor and the scenario suite failing on timing (#431)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T11:14:23Z",
          "tree_id": "0806a42dc8c0b685858f9e503884def51f3a6138",
          "url": "https://github.com/andrewheberle/flarefs/commit/28958e0ee19afed1320686ccfed06d9245981026"
        },
        "date": 1797419667000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 542,
            "range": "p90 +1.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.6,
            "range": "p90 +1.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.5,
            "range": "p90 +0.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 164.1,
            "range": "p90 +0.2",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.3",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.4,
            "range": "p90 +0.7",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1008.8,
            "range": "p90 +1.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 493.5,
            "range": "p90 +0.6",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 550.1,
            "range": "p90 +0.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 492.7,
            "range": "p90 +1.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231.7,
            "range": "p90 +2.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 221.8,
            "range": "p90 +2.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 647.3,
            "range": "p90 +1.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "773bebd944f8240f45da811316f5b53b0d093ee0",
          "message": "chore(deps): update dependency @cloudflare/vitest-plugin to v1.12.0 (#428)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-16T11:52:56Z",
          "tree_id": "26526d613f3e8a1b0814e07e1cdd16eab4f551a2",
          "url": "https://github.com/andrewheberle/flarefs/commit/773bebd944f8240f45da811316f5b53b0d093ee0"
        },
        "date": 1797421980000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 542.5,
            "range": "p90 +2.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 56.1,
            "range": "p90 +2.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.3,
            "range": "p90 +0.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 164.3,
            "range": "p90 +0.5",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 107.9,
            "range": "p90 +0.8",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1004.8,
            "range": "p90 +0.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 492.6,
            "range": "p90 +0.8",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 549.4,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 493.1,
            "range": "p90 +1.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 230.9,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 225.8,
            "range": "p90 +0.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 648.7,
            "range": "p90 +0.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "7781a2543126c4bfb97645ec26c4bb4660ca6c34",
          "message": "chore: enhance README with additional badges (#432)",
          "timestamp": "2026-12-16T12:05:10Z",
          "tree_id": "1e846233a79c80deee7168e6157d8e3433d6be09",
          "url": "https://github.com/andrewheberle/flarefs/commit/7781a2543126c4bfb97645ec26c4bb4660ca6c34"
        },
        "date": 1797422713000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 542.4,
            "range": "p90 +16.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 56.1,
            "range": "p90 +0.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.4,
            "range": "p90 +2.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 163.5,
            "range": "p90 +0.8",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +1.5",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 107.8,
            "range": "p90 +1.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1004.4,
            "range": "p90 +3.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 492.4,
            "range": "p90 +3.7",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 548.9,
            "range": "p90 +0.5",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 493.1,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 230.8,
            "range": "p90 +1.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 225.6,
            "range": "p90 +32.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 647.3,
            "range": "p90 +16.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "55f1b0fc75902bb961a03c0f0719af6facc70d69",
          "message": "chore(deps): update dependency wrangler to v4.174.0 (#429)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-16T12:05:33Z",
          "tree_id": "e124d8f3c0f125728fb05a89584416e360cd4b15",
          "url": "https://github.com/andrewheberle/flarefs/commit/55f1b0fc75902bb961a03c0f0719af6facc70d69"
        },
        "date": 1797422737000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 540.2,
            "range": "p90 +2.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 54.9,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 54.6,
            "range": "p90 +0.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 161.9,
            "range": "p90 +0.6",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.7",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 107.3,
            "range": "p90 +1.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1001,
            "range": "p90 +3.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 493.3,
            "range": "p90 +0.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 547.5,
            "range": "p90 +0.5",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 491.8,
            "range": "p90 +0.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231.7,
            "range": "p90 +1.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 220.9,
            "range": "p90 +0.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 645.7,
            "range": "p90 +3.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "35becb5fd1540c2afc48724d9e1dc8ed9178a76b",
          "message": "docs: warn that writing a database from two machines can lose data (#437)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T14:15:48Z",
          "tree_id": "16d1cc654a6c8be79778d3701a1e94ab8e373503",
          "url": "https://github.com/andrewheberle/flarefs/commit/35becb5fd1540c2afc48724d9e1dc8ed9178a76b"
        },
        "date": 1797430552000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 542.6,
            "range": "p90 +1.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.5,
            "range": "p90 +0.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.3,
            "range": "p90 +0.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 163.9,
            "range": "p90 +1.3",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 107.9,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1008.4,
            "range": "p90 +0.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 493.7,
            "range": "p90 +0.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 549.8,
            "range": "p90 +13.5",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 492.7,
            "range": "p90 +1.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231.2,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 227.6,
            "range": "p90 +1.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 651,
            "range": "p90 +3.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "009d5c3f2c644182127f8673b5a2214e51085894",
          "message": "feat(server): take service keys with the mcp scope at /mcp (#438)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T02:45:33Z",
          "tree_id": "8af2d7c72ae3949592a538b2e98f18ee5038d7c5",
          "url": "https://github.com/andrewheberle/flarefs/commit/009d5c3f2c644182127f8673b5a2214e51085894"
        },
        "date": 1797475537000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 543.7,
            "range": "p90 +1.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 56,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.6,
            "range": "p90 +0.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 164.2,
            "range": "p90 +2.5",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.2,
            "range": "p90 +0.9",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1007.9,
            "range": "p90 +0.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 492.7,
            "range": "p90 +0.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 549.6,
            "range": "p90 +0.7",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +1.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 493.6,
            "range": "p90 +2.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231.4,
            "range": "p90 +0.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 229.4,
            "range": "p90 +0.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 650.1,
            "range": "p90 +1.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "f55ec31b0279f4874c5c11f710ccac516e05fe09",
          "message": "fix(client): fail an open file whose content another machine changed (#441)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T04:16:56Z",
          "tree_id": "d742a7bac397da648ddb3c016c3aeb89fdd63ab6",
          "url": "https://github.com/andrewheberle/flarefs/commit/f55ec31b0279f4874c5c11f710ccac516e05fe09"
        },
        "date": 1797481020000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 541.6,
            "range": "p90 +16.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.7,
            "range": "p90 +8.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 54.7,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +2.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 162.9,
            "range": "p90 +1.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +1.8",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 107.6,
            "range": "p90 +1.3",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1006.5,
            "range": "p90 +0.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 491.9,
            "range": "p90 +5.7",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 548.4,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 492.7,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 230.7,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 224.2,
            "range": "p90 +0.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 650.2,
            "range": "p90 +3.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "21ab407d855a3383e4b8dc8658097028033196c5",
          "message": "fix(server)!: let only one Session at a time have a file open for writing (#442)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T06:01:40Z",
          "tree_id": "81a1bb1d1a6c5693e2d9a5458d5cab202f955da2",
          "url": "https://github.com/andrewheberle/flarefs/commit/21ab407d855a3383e4b8dc8658097028033196c5"
        },
        "date": 1797487304000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 542.1,
            "range": "p90 +1.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.3,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.1,
            "range": "p90 +0.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 164.2,
            "range": "p90 +0.2",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.9,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1005.2,
            "range": "p90 +17.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 492.5,
            "range": "p90 +1.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.6",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 549,
            "range": "p90 +5.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 493.3,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231.4,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 227.4,
            "range": "p90 +1.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 649.5,
            "range": "p90 +2.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "3b60b94f622b8e17248d53871a3633e5da1d014e",
          "message": "docs: record ADR 0044, a tray app that shows each mount and signs the user back in (#452)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T07:28:10Z",
          "tree_id": "09ac04ee6ed7cbfcd1f9394e21f556c1dd2f36ff",
          "url": "https://github.com/andrewheberle/flarefs/commit/3b60b94f622b8e17248d53871a3633e5da1d014e"
        },
        "date": 1797492493000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 542.4,
            "range": "p90 +1.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.1,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55,
            "range": "p90 +1.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 163.3,
            "range": "p90 +1.5",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 107.8,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1005.2,
            "range": "p90 +1.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 491.8,
            "range": "p90 +0.8",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +1.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 549.6,
            "range": "p90 +2.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 492.9,
            "range": "p90 +1.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 230.6,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 226.8,
            "range": "p90 +19.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 648.9,
            "range": "p90 +8.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "248c8bb82e52c22e9c880d314ed563509a91278b",
          "message": "feat(server): renew a Session's sign-in over its WebSocket (#443)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T07:43:51Z",
          "tree_id": "879d075cb590e54d1bbd27c47ac6deb16bae31ee",
          "url": "https://github.com/andrewheberle/flarefs/commit/248c8bb82e52c22e9c880d314ed563509a91278b"
        },
        "date": 1797493435000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 542.4,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.3,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.2,
            "range": "p90 +1.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 164.7,
            "range": "p90 +0.6",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.3",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108,
            "range": "p90 +0.3",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1003.7,
            "range": "p90 +0.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 493.1,
            "range": "p90 +0.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 548.9,
            "range": "p90 +1.6",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 492.8,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231.8,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 224.6,
            "range": "p90 +0.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 648.5,
            "range": "p90 +1.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "86420a7797e89f82bb36073ba5353fcaf597140b",
          "message": "fix(client): fail a flush waiting on a Commit that went to a Conflicted copy (#455)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T09:10:55Z",
          "tree_id": "307cb773dc5459fc49bdc50cd8fd86be746393c9",
          "url": "https://github.com/andrewheberle/flarefs/commit/86420a7797e89f82bb36073ba5353fcaf597140b"
        },
        "date": 1797498659000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 542.7,
            "range": "p90 +88.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.2,
            "range": "p90 +31.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 54.9,
            "range": "p90 +9.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 164.2,
            "range": "p90 +24.3",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 107.7,
            "range": "p90 +1.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1003.3,
            "range": "p90 +0.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 493.4,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 549.8,
            "range": "p90 +21.6",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 493,
            "range": "p90 +19.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231.1,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 226.7,
            "range": "p90 +7.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 649.8,
            "range": "p90 +12.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "4f6088fc5fc79b74868b01d2f5a86fb54675db46",
          "message": "feat(client): renew a Session's sign-in in place (#454)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T09:37:59Z",
          "tree_id": "f3bfac4bf50c57b2f45009d9bdf3b6a196b44d9d",
          "url": "https://github.com/andrewheberle/flarefs/commit/4f6088fc5fc79b74868b01d2f5a86fb54675db46"
        },
        "date": 1797500283000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 541.6,
            "range": "p90 +4.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.2,
            "range": "p90 +12.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 54.9,
            "range": "p90 +82.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 162.6,
            "range": "p90 +0.7",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 107.2,
            "range": "p90 +1.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1006.1,
            "range": "p90 +255.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 491.2,
            "range": "p90 +12.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +1.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 549.1,
            "range": "p90 +0.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 493,
            "range": "p90 +6.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231.3,
            "range": "p90 +83.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 225,
            "range": "p90 +110.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 652.7,
            "range": "p90 +77.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "ebd447310dd7aa6853877afd9a02921f1c1a8e69",
          "message": "feat(web): renew a Session's sign-in through a Worker route (#456)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T10:42:01Z",
          "tree_id": "4a7a775b2523bbd41c70f169418afb6a4963b5b5",
          "url": "https://github.com/andrewheberle/flarefs/commit/ebd447310dd7aa6853877afd9a02921f1c1a8e69"
        },
        "date": 1797504126000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 541.6,
            "range": "p90 +72.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55,
            "range": "p90 +130.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 54.7,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 163.6,
            "range": "p90 +0.6",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 107.4,
            "range": "p90 +1.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1004.2,
            "range": "p90 +480.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 492.3,
            "range": "p90 +0.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.5",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 615.8,
            "range": "p90 +223.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 492.5,
            "range": "p90 +5.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 230.9,
            "range": "p90 +1.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 226,
            "range": "p90 +0.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 649.3,
            "range": "p90 +0.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "737b08b4782226a47a5efa73e137eac94684666c",
          "message": "feat(server): keep a dropped Session's Handles for 90 s, and resume it on reconnect (#458)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T14:15:16Z",
          "tree_id": "667af49ba410c89f118347016579d19885d5b6d4",
          "url": "https://github.com/andrewheberle/flarefs/commit/737b08b4782226a47a5efa73e137eac94684666c"
        },
        "date": 1797516921000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 541.3,
            "range": "p90 +73.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 54.8,
            "range": "p90 +30.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 54.8,
            "range": "p90 +8.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 162.2,
            "range": "p90 +1.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 107.8,
            "range": "p90 +27.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1004.5,
            "range": "p90 +0.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 492.2,
            "range": "p90 +0.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.7",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 549.7,
            "range": "p90 +1.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 492.3,
            "range": "p90 +115.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 230.9,
            "range": "p90 +1.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 224.4,
            "range": "p90 +0.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 647.3,
            "range": "p90 +5.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "f92286b67a9912504e0e50a83d70f7c00c88b868",
          "message": "fix(client): rewinddir, long names and truncation times on Linux (#460)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T00:12:49Z",
          "tree_id": "dcca053e714b363d33d08bc3858ab874074120d1",
          "url": "https://github.com/andrewheberle/flarefs/commit/f92286b67a9912504e0e50a83d70f7c00c88b868"
        },
        "date": 1797552773000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 543.6,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.9,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.6,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 163.8,
            "range": "p90 +0.9",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.3,
            "range": "p90 +0.9",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1006.1,
            "range": "p90 +1.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 493.7,
            "range": "p90 +3.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 551.7,
            "range": "p90 +0.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 492.9,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231.8,
            "range": "p90 +3.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 224.8,
            "range": "p90 +0.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 648.6,
            "range": "p90 +2.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "b907bc4ba3e94486efbe3825dabf42d3049de73d",
          "message": "fix: show a folder's new times after a name in it changes (#464)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T02:49:55Z",
          "tree_id": "0c71147a849fdf77544669d118d0970c8e0d634c",
          "url": "https://github.com/andrewheberle/flarefs/commit/b907bc4ba3e94486efbe3825dabf42d3049de73d"
        },
        "date": 1797562198000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 541.7,
            "range": "p90 +2.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 54.9,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 54.9,
            "range": "p90 +13.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 163.8,
            "range": "p90 +1.0",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 107.3,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1003.7,
            "range": "p90 +0.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 493.1,
            "range": "p90 +2.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 549.5,
            "range": "p90 +0.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 492.7,
            "range": "p90 +7.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 230.9,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 224.6,
            "range": "p90 +2.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 652.7,
            "range": "p90 +2.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "d03d48454dc4411cfce0847aa444dcaad7d701fe",
          "message": "test(client): record Renews in the order they were written (#467)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T03:49:14Z",
          "tree_id": "61510fc1e3bf131d3d00d59a85d71b013cd4e6ca",
          "url": "https://github.com/andrewheberle/flarefs/commit/d03d48454dc4411cfce0847aa444dcaad7d701fe"
        },
        "date": 1797565757000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 543,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.6,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.6,
            "range": "p90 +0.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 164.5,
            "range": "p90 +0.3",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.4",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.1,
            "range": "p90 +0.3",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1006.9,
            "range": "p90 +0.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 492,
            "range": "p90 +1.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 548.7,
            "range": "p90 +0.8",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.8",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 492.4,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231.3,
            "range": "p90 +1.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 224.2,
            "range": "p90 +1.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 647.3,
            "range": "p90 +1.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "339930010+shrew-releaser[bot]@users.noreply.github.com",
            "name": "shrew-releaser[bot]",
            "username": "shrew-releaser[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "52873fb61f24bf6b08b557089e801ae141768cb9",
          "message": "chore(release): v0.7.0 (#413)\n\nCo-authored-by: shrew-releaser[bot] <339930010+shrew-releaser[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-18T04:15:40Z",
          "tree_id": "f7c75f4adbcb2638734c96e7257619a6ed7eb078",
          "url": "https://github.com/andrewheberle/flarefs/commit/52873fb61f24bf6b08b557089e801ae141768cb9"
        },
        "date": 1797567343000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 543.8,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 55.9,
            "range": "p90 +0.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 55.8,
            "range": "p90 +0.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 164,
            "range": "p90 +0.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.2,
            "range": "p90 +1.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1007.3,
            "range": "p90 +0.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 493.3,
            "range": "p90 +1.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 552.3,
            "range": "p90 +0.7",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 493.9,
            "range": "p90 +2.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 231.1,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 224.7,
            "range": "p90 +1.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 651.9,
            "range": "p90 +7.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
      },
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
          "id": "1727695dfc715f3eeae7abcb992572f8a5b1c407",
          "message": "ci(client): chart headline scenario times for the README (#474)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T06:54:28Z",
          "tree_id": "c7817bba565b44a6fb9c9381dcefbfa984adb794",
          "url": "https://github.com/andrewheberle/flarefs/commit/1727695dfc715f3eeae7abcb992572f8a5b1c407"
        },
        "date": 1797578248464,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 542.3,
            "range": "p90 +2.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.5,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 55.3,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 164.3,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 107.4,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1006.2,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 492.2,
            "range": "p90 +2.6",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 548.9,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 493.1,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231.1,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 228.6,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 649.2,
            "range": "p90 +1.8",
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
      },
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
          "id": "abc4ef519698665194b44ab915a11b354fa96923",
          "message": "ci(client): keep an action's history when its noisy mark changes (#476)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T08:29:42Z",
          "tree_id": "5123c5ef86d503217ad9561c8ee744b74f5eeffd",
          "url": "https://github.com/andrewheberle/flarefs/commit/abc4ef519698665194b44ab915a11b354fa96923"
        },
        "date": 1797583975175,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 542,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.3,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 55.2,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 163.4,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 107.1,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1004.9,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 493.1,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 550,
            "range": "p90 +2.6",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 492.7,
            "range": "p90 +2.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 226,
            "range": "p90 +5.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 648.4,
            "range": "p90 +2.7",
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
      },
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
          "id": "b1f7d08a01bf0541228a7c4a8f43cb6bd2e151e1",
          "message": "chore(deps): group the MCP SDK's packages in Renovate (#477)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T08:36:33Z",
          "tree_id": "9e40643ada137dd713a1ed951fb8dacbe7bc3aed",
          "url": "https://github.com/andrewheberle/flarefs/commit/b1f7d08a01bf0541228a7c4a8f43cb6bd2e151e1"
        },
        "date": 1797584431839,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 542.7,
            "range": "p90 +1.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.4,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 55.3,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 163.5,
            "range": "p90 +1.9",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 107.9,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1004.3,
            "range": "p90 +3.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 491.6,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 549.5,
            "range": "p90 +3.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 493.3,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 230.8,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 224.7,
            "range": "p90 +1.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 648.1,
            "range": "p90 +4.8",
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
      },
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
          "id": "258078a6d27020a57758df9a2da21ef3003667bd",
          "message": "fix(client): refuse an open for writing without waiting to log who has the file open (#475)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T16:57:44+08:00",
          "tree_id": "93ae40709a830a58ad7325a7005ff13121004c3a",
          "url": "https://github.com/andrewheberle/flarefs/commit/258078a6d27020a57758df9a2da21ef3003667bd"
        },
        "date": 1797585645100,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 541.6,
            "range": "p90 +15.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 54.9,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 54.9,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 162.9,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 107.3,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1003.5,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 492.6,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 549.3,
            "range": "p90 +4.9",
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
            "range": "p90 +2.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 230.7,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 224,
            "range": "p90 +40.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 649.1,
            "range": "p90 +3.2",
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
      },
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
          "id": "cdce6cc91e58a2c9174ae68b1a6749b24b725c04",
          "message": "perf(server): check only the chunks a Commit's base Generation lacks (#481)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T10:17:34Z",
          "tree_id": "759ce4f63debe12b8ba4181e8e11067da3d47503",
          "url": "https://github.com/andrewheberle/flarefs/commit/cdce6cc91e58a2c9174ae68b1a6749b24b725c04"
        },
        "date": 1797590598471,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 541.9,
            "range": "p90 +13.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 55.1,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 163.1,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 107.6,
            "range": "p90 +0.2",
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
            "value": 1005.9,
            "range": "p90 +15.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 492.4,
            "range": "p90 +9.6",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 548.2,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 491.9,
            "range": "p90 +23.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231.1,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 224.1,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 646.9,
            "range": "p90 +3.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "a029a2de154fb996300352f755eaed2f68a8100a",
          "message": "perf(server): share extent pages between Generations (#482)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T11:57:40Z",
          "tree_id": "e8fa40165e77e4ab7262bf992c2ac40a7308ca29",
          "url": "https://github.com/andrewheberle/flarefs/commit/a029a2de154fb996300352f755eaed2f68a8100a"
        },
        "date": 1797596439441,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 542.2,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.1,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 55.2,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 164,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 107.8,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1006,
            "range": "p90 +1.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 492.1,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 549.9,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 494,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 227.5,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 648.2,
            "range": "p90 +2.4",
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
      },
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
          "id": "3c1e81a475d4bb93c2979071ff1876b45019494b",
          "message": "perf(server): move stored extent lists to shared pages (#485)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T13:01:25Z",
          "tree_id": "20c1112d797c81fee273cb969066c8c849915dbf",
          "url": "https://github.com/andrewheberle/flarefs/commit/3c1e81a475d4bb93c2979071ff1876b45019494b"
        },
        "date": 1797600292349,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 542.1,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.4,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 55.3,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 162.7,
            "range": "p90 +1.5",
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
            "value": 108.1,
            "range": "p90 +1.0",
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
            "value": 1006.9,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 492.4,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 548.9,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 492.3,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 232.2,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 222.7,
            "range": "p90 +3.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 647.4,
            "range": "p90 +1.0",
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
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "35e0643b136ed22f73c826cb72c5345e40096d0a",
          "message": "fix(deps): update module github.com/coder/websocket to v1.8.17 (#483)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-18T22:03:53+08:00",
          "tree_id": "cd28a8c588d203323c7522c67fb185b00baf3d52",
          "url": "https://github.com/andrewheberle/flarefs/commit/35e0643b136ed22f73c826cb72c5345e40096d0a"
        },
        "date": 1797605313907,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 540.4,
            "range": "p90 +3.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 54.7,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 162.7,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 107.3,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1004.5,
            "range": "p90 +3.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 493.4,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 549,
            "range": "p90 +0.2",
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
            "value": 492.8,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 230.8,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 222.1,
            "range": "p90 +2.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 647.3,
            "range": "p90 +2.7",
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
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "e655d22764a9b37712b6904ab478916c46f3e05a",
          "message": "fix(deps): update mcp typescript sdk to v2.6.0 (#479)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-18T22:04:13+08:00",
          "tree_id": "cdfabcec296fc2df71c2a4cf50d0d41a8919694c",
          "url": "https://github.com/andrewheberle/flarefs/commit/e655d22764a9b37712b6904ab478916c46f3e05a"
        },
        "date": 1797605947149,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 541.8,
            "range": "p90 +81.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.2,
            "range": "p90 +15.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 54.9,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 163.3,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 107.2,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1005.5,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 492.7,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 550.6,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 492.1,
            "range": "p90 +52.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 226,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 649.8,
            "range": "p90 +0.5",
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
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "1e1253841e6221b00187e0647d16b68afb68db12",
          "message": "chore(deps): update dependency @playwright/test to v1.66.1 (#465)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-18T22:04:33+08:00",
          "tree_id": "062574b62118e9728a74d1284760bad684d7edfa",
          "url": "https://github.com/andrewheberle/flarefs/commit/1e1253841e6221b00187e0647d16b68afb68db12"
        },
        "date": 1797606146519,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 542.8,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.7,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 55.6,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 164.3,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 107.9,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1007.9,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 492.3,
            "range": "p90 +1.8",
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
            "value": 552.1,
            "range": "p90 +0.9",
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
            "value": 493.2,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231.1,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 224.7,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 649.7,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "242d73e10c5e8429ef3469bec9718e360d21cd9b",
          "message": "feat(server): accept Commits that send only the extents that changed (#487)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T14:28:18Z",
          "tree_id": "4cdd34f6f379e47bccc8b843c5905889e3e0bf46",
          "url": "https://github.com/andrewheberle/flarefs/commit/242d73e10c5e8429ef3469bec9718e360d21cd9b"
        },
        "date": 1797607278403,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 542.5,
            "range": "p90 +4.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 54.9,
            "range": "p90 +3.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 163.3,
            "range": "p90 +0.8",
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
            "value": 106.7,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1002,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 492.5,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 550.2,
            "range": "p90 +2.6",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 492.5,
            "range": "p90 +2.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 230.6,
            "range": "p90 +3.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 223.5,
            "range": "p90 +1.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 648.3,
            "range": "p90 +14.9",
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
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "5f946ef84dc7651f94cebfb1ba97e2aa28e51bb0",
          "message": "fix(deps): update dependency @cloudflare/workers-oauth-provider to v1.5.0 (#463)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-18T23:10:39+08:00",
          "tree_id": "987509860acac9c7ab7dd838ceb22e7b3d859665",
          "url": "https://github.com/andrewheberle/flarefs/commit/5f946ef84dc7651f94cebfb1ba97e2aa28e51bb0"
        },
        "date": 1797608350259,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 542.7,
            "range": "p90 +3.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.5,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 55.2,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 164.2,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 107.3,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1006.6,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 491.8,
            "range": "p90 +1.1",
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
            "value": 547.5,
            "range": "p90 +2.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 492.6,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 230.9,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 226.1,
            "range": "p90 +1.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 648.4,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "574a8a72c96007859107c841e2353e6da696c9e7",
          "message": "chore(deps): update dependency @cloudflare/vitest-plugin to v1.13.0 (#439)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-18T23:14:30+08:00",
          "tree_id": "15e2e5773f48635d572d925e6262efab4c12d4bb",
          "url": "https://github.com/andrewheberle/flarefs/commit/574a8a72c96007859107c841e2353e6da696c9e7"
        },
        "date": 1797608926763,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 542.6,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.6,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 55.2,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 164.7,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108.2,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1008.5,
            "range": "p90 +3.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 492.9,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 549.4,
            "range": "p90 +3.8",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 493,
            "range": "p90 +2.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231.3,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 229.4,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 649.4,
            "range": "p90 +4.4",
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
      },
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
          "id": "2d8362ff4b6259c354a44b036d20adbc6ece5e58",
          "message": "perf(client): send only the extents that changed in a Commit (#489)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T15:55:31Z",
          "tree_id": "4f08b2b1e4b32d112841f266d46efd62d8a0a383",
          "url": "https://github.com/andrewheberle/flarefs/commit/2d8362ff4b6259c354a44b036d20adbc6ece5e58"
        },
        "date": 1797610814804,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 542.4,
            "range": "p90 +1.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.4,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 55.3,
            "range": "p90 +4.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 163.4,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 107.9,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1003.7,
            "range": "p90 +2.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 492.5,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 549.7,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 493.1,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 223.3,
            "range": "p90 +2.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 647.8,
            "range": "p90 +5.8",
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
      },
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
          "id": "7a4434bd9a1ba04a6f0cf44c7a4229ac9af84f70",
          "message": "perf: read only what changed in a file's extents since the client's copy (#490)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T01:12:09Z",
          "tree_id": "b6ae7ff44bd519eadeb3929cbfaa060a6f7f1f93",
          "url": "https://github.com/andrewheberle/flarefs/commit/7a4434bd9a1ba04a6f0cf44c7a4229ac9af84f70"
        },
        "date": 1797644175659,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 543.7,
            "range": "p90 +46.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 56,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 55.8,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 163.9,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1007.1,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 493.3,
            "range": "p90 +2.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 552,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 494,
            "range": "p90 +3.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231.7,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 225.2,
            "range": "p90 +2.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 656.1,
            "range": "p90 +0.6",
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
      },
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
          "id": "392b27a7c94155a03922f6ce4b1cea12cf704ec0",
          "message": "feat: give a Volume an Incarnation, and react in the client when a Rollback changes it (#493)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T04:01:46Z",
          "tree_id": "8c928901849de66cef2ede02c3544c3304cb1768",
          "url": "https://github.com/andrewheberle/flarefs/commit/392b27a7c94155a03922f6ce4b1cea12cf704ec0"
        },
        "date": 1797654371148,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 542.2,
            "range": "p90 +3.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.4,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 55.2,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 163,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 107.2,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1004.8,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 493.8,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 549.4,
            "range": "p90 +3.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 492.9,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231.3,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 224.4,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 649.3,
            "range": "p90 +0.3",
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
      },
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
          "id": "fc3b3b2c081c0e0895e67458d02b3b90244381b3",
          "message": "feat(server): let the operator roll a Volume back to a moment in the last 30 days (#495)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T05:50:20Z",
          "tree_id": "039bb779cd3446b0322e1a5de915ccf44ed4c372",
          "url": "https://github.com/andrewheberle/flarefs/commit/fc3b3b2c081c0e0895e67458d02b3b90244381b3"
        },
        "date": 1797660847833,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 540.5,
            "range": "p90 +46.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 54.8,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 54.7,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 161.3,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 106.3,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 999.4,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 491,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 547.5,
            "range": "p90 +78.8",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 492.7,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 219.3,
            "range": "p90 +4.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 647.9,
            "range": "p90 +2.0",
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
      },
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
          "id": "0ade5c4ba7383e89fbcd123affaf44ec18f8bdba",
          "message": "feat(server): export a Volume, sealed, for Backups (#497)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T07:48:07Z",
          "tree_id": "42ec23ffadc46e09ae131b32292801083e582121",
          "url": "https://github.com/andrewheberle/flarefs/commit/0ade5c4ba7383e89fbcd123affaf44ec18f8bdba"
        },
        "date": 1797667945720,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 542.6,
            "range": "p90 +2.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.3,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 55.2,
            "range": "p90 +2.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 163.6,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 107.3,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1006.5,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 493.4,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 549.6,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 492.8,
            "range": "p90 +2.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231.5,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 227.1,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 648.7,
            "range": "p90 +0.9",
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
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "058b71e60d517407309203c05a2fc4461641f758",
          "message": "chore(deps): update debian:trixie docker digest to a6a49c7 (#494)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-19T16:16:59+08:00",
          "tree_id": "17dc5edee46017ed31f734738af1e288fd4c2fc3",
          "url": "https://github.com/andrewheberle/flarefs/commit/058b71e60d517407309203c05a2fc4461641f758"
        },
        "date": 1797669960363,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 541.2,
            "range": "p90 +7.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.7,
            "range": "p90 +2.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 54.9,
            "range": "p90 +98.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 162.3,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 107.4,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1006.1,
            "range": "p90 +29.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 491.1,
            "range": "p90 +3.4",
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
            "value": 549.3,
            "range": "p90 +120.5",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 492,
            "range": "p90 +5.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231.1,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 225.2,
            "range": "p90 +89.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 649.2,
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
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "c20a882f291a6dfb291725c588c781df29349c5d",
          "message": "chore(deps): update actions/create-github-app-token action to v3.5.0 (#492)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-19T16:17:26+08:00",
          "tree_id": "91def05078617b68aeb5c9f8b8f3c48e5c2ccab2",
          "url": "https://github.com/andrewheberle/flarefs/commit/c20a882f291a6dfb291725c588c781df29349c5d"
        },
        "date": 1797669989653,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 541.6,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.3,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 55.4,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 163.5,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108.1,
            "range": "p90 +1.2",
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
            "value": 1003.9,
            "range": "p90 +2.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 491.9,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 548.7,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 492.2,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231.6,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 222.9,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 648.4,
            "range": "p90 +1.0",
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
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "5018104982655bfde9cdd3a81b93e1d7c4407474",
          "message": "chore(deps): update googleapis/release-please-action action to v5.0.4 (#491)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-19T16:17:58+08:00",
          "tree_id": "4bab545e9fc03a1980fda40427992182a1841a42",
          "url": "https://github.com/andrewheberle/flarefs/commit/5018104982655bfde9cdd3a81b93e1d7c4407474"
        },
        "date": 1797670168606,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 542,
            "range": "p90 +70.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 54.9,
            "range": "p90 +3.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 54.9,
            "range": "p90 +20.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 164.3,
            "range": "p90 +3.3",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 107.3,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1002.6,
            "range": "p90 +2.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 493.4,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 551.8,
            "range": "p90 +33.9",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 492.9,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231.1,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 221.4,
            "range": "p90 +3.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 651,
            "range": "p90 +6.9",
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
      },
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
          "id": "89f63bdc65b20fd3a4491f56fab8499a83f0dd4e",
          "message": "feat(client): take Backups of a Volume into a local folder (#498)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T09:17:07Z",
          "tree_id": "ba3df52e072678c36319d435e1da3cd15577877b",
          "url": "https://github.com/andrewheberle/flarefs/commit/89f63bdc65b20fd3a4491f56fab8499a83f0dd4e"
        },
        "date": 1797673297241,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 543.6,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.7,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 55.5,
            "range": "p90 +0.3",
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
            "value": 163.9,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108.6,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1002.6,
            "range": "p90 +3.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 492.2,
            "range": "p90 +0.0",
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
            "value": 548.3,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 492.5,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231.4,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 224,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 647.5,
            "range": "p90 +4.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "4a7536a25251958ee4ef9c7506e3ba6679973d64",
          "message": "feat(client): schedule Backups with systemd units and a container image (#500)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T09:56:28Z",
          "tree_id": "0d24f788b364c35182aefda7053e2766621397e2",
          "url": "https://github.com/andrewheberle/flarefs/commit/4a7536a25251958ee4ef9c7506e3ba6679973d64"
        },
        "date": 1797675659863,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 541.8,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.1,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 55.2,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 162.2,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 107.5,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1008,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 494.1,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 549.5,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 493.1,
            "range": "p90 +2.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231.2,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 226.7,
            "range": "p90 +2.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 650.8,
            "range": "p90 +2.2",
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
      },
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
          "id": "bfa61c9631e4ceee04520b8fc8e1b551674a75a9",
          "message": "docs: settle restoring files from a Backup, and repairing lost chunks (#502)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T18:03:58+08:00",
          "tree_id": "68f1d5a15359f92c0c3dc4cfc9169304440720e6",
          "url": "https://github.com/andrewheberle/flarefs/commit/bfa61c9631e4ceee04520b8fc8e1b551674a75a9"
        },
        "date": 1797676086881,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 540.3,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 54.6,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 54.7,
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
            "value": 162.2,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 107.2,
            "range": "p90 +0.8",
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
            "value": 1001.9,
            "range": "p90 +2.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 490.5,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 547.3,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 490.6,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 230.1,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 219.5,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 647.3,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "2bac1addd38fe162dbfd2d619776309a234da4a0",
          "message": "feat(client): list the snapshots and files in a Backup (#503)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T11:05:38Z",
          "tree_id": "81ba609364b517bfeb447a9fb6dd885b05ba5ada",
          "url": "https://github.com/andrewheberle/flarefs/commit/2bac1addd38fe162dbfd2d619776309a234da4a0"
        },
        "date": 1797679779051,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 541.9,
            "range": "p90 +3.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.2,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 55,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 163.7,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 107.4,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1006.4,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 492,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 548.4,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 492.5,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231.3,
            "range": "p90 +2.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 226.3,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 650.4,
            "range": "p90 +0.8",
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
      },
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
          "id": "71afd0a0cf7ccf29b344486b1ee50692b6b568a3",
          "message": "test(client): hold a chunk request from the server until its cost has nearly passed (#518)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T12:03:19Z",
          "tree_id": "1ba62589bb55c2a75cf522e353cc84edc42758f9",
          "url": "https://github.com/andrewheberle/flarefs/commit/71afd0a0cf7ccf29b344486b1ee50692b6b568a3"
        },
        "date": 1797683269243,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 550,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.2,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 54.7,
            "range": "p90 +1.6",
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
            "value": 162.1,
            "range": "p90 +0.3",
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
            "value": 106.5,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1000.8,
            "range": "p90 +1.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 498.6,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 555.5,
            "range": "p90 +2.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 499.8,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 230.9,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 219.9,
            "range": "p90 +2.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 656.9,
            "range": "p90 +45.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "bef7f8505286fd835e99fcbf704d3100cfe2ae84",
          "message": "feat(client): restore files from a Backup to a local folder (#517)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T12:20:36Z",
          "tree_id": "ee723e5ee04326cd09dd767719162dc27f68bac6",
          "url": "https://github.com/andrewheberle/flarefs/commit/bef7f8505286fd835e99fcbf704d3100cfe2ae84"
        },
        "date": 1797684408347,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 548,
            "range": "p90 +111.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 54.9,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 54.8,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 162.5,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 107.2,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1004,
            "range": "p90 +39.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 499.3,
            "range": "p90 +16.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 553.9,
            "range": "p90 +181.6",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 499.6,
            "range": "p90 +116.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231.1,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 225.3,
            "range": "p90 +49.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 650.8,
            "range": "p90 +29.8",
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
      },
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
          "id": "b0447658ff28227f6ade20fa170da25ed6f653b1",
          "message": "docs: settle Chunk passes for chunk requests (ADR 0046) (#522)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T20:30:10+08:00",
          "tree_id": "77d7e4aeb949564a597a7bb99aefef66af8b5cad",
          "url": "https://github.com/andrewheberle/flarefs/commit/b0447658ff28227f6ade20fa170da25ed6f653b1"
        },
        "date": 1797684951055,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 549.3,
            "range": "p90 +15.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.3,
            "range": "p90 +11.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 55.3,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 163.8,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1004.7,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 497.7,
            "range": "p90 +2.5",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 554,
            "range": "p90 +3.2",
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
            "value": 499.4,
            "range": "p90 +2.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 223,
            "range": "p90 +3.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 653.1,
            "range": "p90 +8.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "98ae883759fad2c03da1ba342c40a177a2e09c87",
          "message": "test(client): recalibrate the common proxy profile's upload cost (#521)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T12:36:43Z",
          "tree_id": "10d365f88647bab27c51888fe00fd81821bf5b17",
          "url": "https://github.com/andrewheberle/flarefs/commit/98ae883759fad2c03da1ba342c40a177a2e09c87"
        },
        "date": 1797685226420,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 353.6,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.7,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 55.6,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 162.6,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 107.6,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1006,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 301.7,
            "range": "p90 +2.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 360.3,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 303.6,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231.5,
            "range": "p90 +8.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 223.6,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 461.5,
            "range": "p90 +87.8",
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
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "3e2140b51baa6c456d50359a94ff7b4dcd592768",
          "message": "chore(deps): update golangci/golangci-lint-action action to v10 (#520)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-19T21:20:01+08:00",
          "tree_id": "af31372cb09d639e8575e1d2b2d90723a1fd9695",
          "url": "https://github.com/andrewheberle/flarefs/commit/3e2140b51baa6c456d50359a94ff7b4dcd592768"
        },
        "date": 1797687866922,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 352.7,
            "range": "p90 +2.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.6,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 55.4,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 163.7,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 107.9,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1007.1,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 302.1,
            "range": "p90 +2.9",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 359.3,
            "range": "p90 +3.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 303.2,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231.1,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 224.3,
            "range": "p90 +2.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 451.8,
            "range": "p90 +10.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "c582eb2fe80f754fce735d5606f8345d185a47e3",
          "message": "fix(server): answer a client's WebSocket close (#525)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T14:39:59Z",
          "tree_id": "aa6f1c958e104a5e349ea6bebb6afe36e29d7232",
          "url": "https://github.com/andrewheberle/flarefs/commit/c582eb2fe80f754fce735d5606f8345d185a47e3"
        },
        "date": 1797692252028,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 351.2,
            "range": "p90 +2.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.5,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 55.4,
            "range": "p90 +1.5",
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
            "value": 163.4,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108.1,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1005.3,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 300.3,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 360.1,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 300.8,
            "range": "p90 +2.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231.4,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 221.5,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 452.5,
            "range": "p90 +4.5",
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
      },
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
          "id": "2601888364c436567729a3331df377eabce55fe6",
          "message": "feat(server): authorize chunk requests by a Chunk pass, without KV (#524)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T15:06:54Z",
          "tree_id": "3200cbe1db0f89d0bcb4b361e94ba8b66d58f95c",
          "url": "https://github.com/andrewheberle/flarefs/commit/2601888364c436567729a3331df377eabce55fe6"
        },
        "date": 1797693932271,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 351.8,
            "range": "p90 +3.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.7,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 55.3,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 164,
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
            "value": 108.3,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1003.7,
            "range": "p90 +5.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 300.1,
            "range": "p90 +2.9",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 359.3,
            "range": "p90 +3.6",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 301.4,
            "range": "p90 +1.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231.4,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 224.1,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 452.5,
            "range": "p90 +6.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "f0046d0368b68bd19ad1426df8944c4b37ef5ab8",
          "message": "feat(client): restore a whole Volume with flarefs restore --to-volume (#526)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-20T05:41:01+08:00",
          "tree_id": "b77fc7ac363067886d2da74c30ea87567dfcdef2",
          "url": "https://github.com/andrewheberle/flarefs/commit/f0046d0368b68bd19ad1426df8944c4b37ef5ab8"
        },
        "date": 1797717499108,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 353.7,
            "range": "p90 +2.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 55.7,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 55.5,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 164.4,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108.3,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1006.8,
            "range": "p90 +2.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 303.8,
            "range": "p90 +2.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 359.9,
            "range": "p90 +2.7",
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
            "value": 303.1,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 231.2,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 224.5,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 453.6,
            "range": "p90 +6.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.1",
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
          "id": "b237787cde0f79b195a373f50bd388bf0139725b",
          "message": "test(client): draw the integration proxy's delays with jitter (#397)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T03:04:14Z",
          "tree_id": "d3feadd641fe2d5ab251e51be90f4cb9ea43c911",
          "url": "https://github.com/andrewheberle/flarefs/commit/b237787cde0f79b195a373f50bd388bf0139725b"
        },
        "date": 1797303859000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4327.8,
            "range": "p90 +2.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1190.4,
            "range": "p90 +16.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 222.5,
            "range": "p90 +1.6",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 78,
            "range": "p90 +5.2",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "72304b12a9139e49e1c210574929d7c0e1711bf1",
          "message": "docs: describe FlareFS as a beta in the README's status (#398)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T03:09:19Z",
          "tree_id": "501138a303d4a4f471859238f61c69145ff5e25c",
          "url": "https://github.com/andrewheberle/flarefs/commit/72304b12a9139e49e1c210574929d7c0e1711bf1"
        },
        "date": 1797304162000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4340.4,
            "range": "p90 +40.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1216.4,
            "range": "p90 +127.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 227.2,
            "range": "p90 +0.4",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 85.3,
            "range": "p90 +0.3",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "753265d9557dab7104c9a2ced686fef24ad81eee",
          "message": "chore(deps): update dependency typescript-eslint to v8.76.0 (#392)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-15T04:00:13Z",
          "tree_id": "b8bdfcb3737d9c637715182d87024c3b2e5ae5e4",
          "url": "https://github.com/andrewheberle/flarefs/commit/753265d9557dab7104c9a2ced686fef24ad81eee"
        },
        "date": 1797307217000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4341.1,
            "range": "p90 +1.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1335.3,
            "range": "p90 +25.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 223.8,
            "range": "p90 +3.6",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 87.3,
            "range": "p90 +1.0",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "460c13a20e71d4403dceb8d3d2286b30f5972368",
          "message": "feat(server): give a Volume a size, and count and push its Used space (#399)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T04:33:58Z",
          "tree_id": "70975ac6573ee5edce1012722ca0e16eb6a5cfe0",
          "url": "https://github.com/andrewheberle/flarefs/commit/460c13a20e71d4403dceb8d3d2286b30f5972368"
        },
        "date": 1797309242000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4350.4,
            "range": "p90 +43.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1226.2,
            "range": "p90 +160.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 225.2,
            "range": "p90 +15.3",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 80.8,
            "range": "p90 +0.7",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "22bd00f245a2b756fa21ceb746b05a56843d6eb8",
          "message": "docs: describe FlareFS as a multi-user file system on Workers, Durable Objects and R2 (#401)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T07:29:45Z",
          "tree_id": "0c6323aa6667e351de384a4bbb13fc9a42cb04ed",
          "url": "https://github.com/andrewheberle/flarefs/commit/22bd00f245a2b756fa21ceb746b05a56843d6eb8"
        },
        "date": 1797319788000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4341.2,
            "range": "p90 +6.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1201.6,
            "range": "p90 +2.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 225.3,
            "range": "p90 +0.1",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 84.5,
            "range": "p90 +1.0",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "a6efffd082a061836aa4e95ee6915d5455e349b4",
          "message": "feat(client): show a Volume's free space and refuse growth past its size (#400)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T07:32:07Z",
          "tree_id": "7bac39b315f60bb1f35a668bd5ada4081a51d203",
          "url": "https://github.com/andrewheberle/flarefs/commit/a6efffd082a061836aa4e95ee6915d5455e349b4"
        },
        "date": 1797319931000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4340.6,
            "range": "p90 +196.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1217.6,
            "range": "p90 +159.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 226,
            "range": "p90 +2.7",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 82.2,
            "range": "p90 +2.5",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "339930010+shrew-releaser[bot]@users.noreply.github.com",
            "name": "shrew-releaser[bot]",
            "username": "shrew-releaser[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "bc41022d97b3cbcaa454b60b32f2ed7072ee926d",
          "message": "chore(release): v0.6.0 (#374)\n\nCo-authored-by: shrew-releaser[bot] <339930010+shrew-releaser[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-15T08:14:10Z",
          "tree_id": "bc8a3196aa51485102b87e22a52bf36892cf2516",
          "url": "https://github.com/andrewheberle/flarefs/commit/bc41022d97b3cbcaa454b60b32f2ed7072ee926d"
        },
        "date": 1797322453000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4335.3,
            "range": "p90 +0.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1206.8,
            "range": "p90 +9.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 225.3,
            "range": "p90 +100.3",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 80.8,
            "range": "p90 +0.8",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "8770812b7444766152687ecfbc710dff39fffe82",
          "message": "test(client): run pjdfstest against a mount in the posix job (#408)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T12:03:54Z",
          "tree_id": "08ee0f862d3cf20bd705bd11d76ae165e869c62e",
          "url": "https://github.com/andrewheberle/flarefs/commit/8770812b7444766152687ecfbc710dff39fffe82"
        },
        "date": 1797336238000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4440.9,
            "range": "p90 +2.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1179.9,
            "range": "p90 +26.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 227,
            "range": "p90 +1.6",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 141.7,
            "range": "p90 +139.7",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "b48fed8fcb641ad95cf9e754fee65d3e8c184c06",
          "message": "chore(deps): update dependency vite to v8.4.4 (#410)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-15T13:20:42Z",
          "tree_id": "6df2db25b478b0d914cd20594bcac4f3b121ce2b",
          "url": "https://github.com/andrewheberle/flarefs/commit/b48fed8fcb641ad95cf9e754fee65d3e8c184c06"
        },
        "date": 1797340845000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4337.9,
            "range": "p90 +16.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1193.7,
            "range": "p90 +2.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 224.7,
            "range": "p90 +2.6",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 85.1,
            "range": "p90 +0.1",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "a21165430d252adce853b53c710b5197043d392d",
          "message": "fix(client): keep an allocation size asked for on Windows (#412)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T14:27:56Z",
          "tree_id": "358dd9199b4b6753d0f91c1384d7aa6ea89583dd",
          "url": "https://github.com/andrewheberle/flarefs/commit/a21165430d252adce853b53c710b5197043d392d"
        },
        "date": 1797344880000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4337.5,
            "range": "p90 +0.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1207.4,
            "range": "p90 +109.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 225.5,
            "range": "p90 +3.2",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 83.7,
            "range": "p90 +2.2",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "2c1b23b2d113b5844f8df97f1b63734cd0300739",
          "message": "docs: a Session renews its sign-in in place (ADR 0041) (#415)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T00:40:21Z",
          "tree_id": "e4c3a8c1c64f8968fe7e3ea189c007ca8294c130",
          "url": "https://github.com/andrewheberle/flarefs/commit/2c1b23b2d113b5844f8df97f1b63734cd0300739"
        },
        "date": 1797381624000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4335.1,
            "range": "p90 +2.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1197.6,
            "range": "p90 +161.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 222.3,
            "range": "p90 +0.1",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 78.5,
            "range": "p90 +0.8",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "f96115ab0c82c03ff4f37fa8272c3627295a9e5f",
          "message": "chore(docs): change whats allowed for PR descriptions (#419)",
          "timestamp": "2026-12-16T01:20:18Z",
          "tree_id": "4039c1f1d063e3d7a84dd3b518944acc57a59ab5",
          "url": "https://github.com/andrewheberle/flarefs/commit/f96115ab0c82c03ff4f37fa8272c3627295a9e5f"
        },
        "date": 1797384021000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4526.7,
            "range": "p90 +96.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1192.6,
            "range": "p90 +6.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 225.9,
            "range": "p90 +1.2",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 81.1,
            "range": "p90 +0.3",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "0649cb7328026a578928d809cba41e1ab08f151c",
          "message": "docs: a file has one name (ADR 0042) (#422)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T01:58:10Z",
          "tree_id": "e08b4aaa48d2ea98bb086f848afd8004c4a5e22b",
          "url": "https://github.com/andrewheberle/flarefs/commit/0649cb7328026a578928d809cba41e1ab08f151c"
        },
        "date": 1797386293000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4323.4,
            "range": "p90 +6.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1207.7,
            "range": "p90 +3.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 222.5,
            "range": "p90 +1.7",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 77.5,
            "range": "p90 +0.2",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "8e404fff2cfbf6bb964e9956d459e8d0b9e3723e",
          "message": "chore: add runing file (#418)",
          "timestamp": "2026-12-16T02:19:28Z",
          "tree_id": "e3d861dd1026550b2b964f60a1e2680540fd7bc5",
          "url": "https://github.com/andrewheberle/flarefs/commit/8e404fff2cfbf6bb964e9956d459e8d0b9e3723e"
        },
        "date": 1797387574000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4351.6,
            "range": "p90 +7.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1202.9,
            "range": "p90 +156.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 226.8,
            "range": "p90 +0.5",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 84.5,
            "range": "p90 +1.1",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "466ec088c93793e6c29e35e13b5fa0f350d69aab",
          "message": "feat(web): leave hidden files and dotfiles out of listings (#423)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T02:27:00Z",
          "tree_id": "c8e78756345caea618d86ed27f8b77eef04751d0",
          "url": "https://github.com/andrewheberle/flarefs/commit/466ec088c93793e6c29e35e13b5fa0f350d69aab"
        },
        "date": 1797388024000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4333.7,
            "range": "p90 +2.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1194,
            "range": "p90 +7.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 227.5,
            "range": "p90 +0.6",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 85,
            "range": "p90 +0.4",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "2e5d71c4df2f8547b37e602ff5e9bc1d13ee41ab",
          "message": "feat(client): show dotfiles as hidden on Windows (#424)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T05:55:01Z",
          "tree_id": "87b593db0ae59cde4ffc7efb043e1e07ccc2c3f6",
          "url": "https://github.com/andrewheberle/flarefs/commit/2e5d71c4df2f8547b37e602ff5e9bc1d13ee41ab"
        },
        "date": 1797400504000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4359.4,
            "range": "p90 +0.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1205.5,
            "range": "p90 +23.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 225.2,
            "range": "p90 +1.5",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 86.7,
            "range": "p90 +5.8",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "6f69748054fcdc37a0ac1a3ec43294c533a8427e",
          "message": "ci: save a core dump when stress-ng crashes (#425)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T06:37:48Z",
          "tree_id": "f1eef79f829d9af4a08a13c550db81e185a7a3e0",
          "url": "https://github.com/andrewheberle/flarefs/commit/6f69748054fcdc37a0ac1a3ec43294c533a8427e"
        },
        "date": 1797403072000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4346,
            "range": "p90 +8.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1208.9,
            "range": "p90 +4.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 225.2,
            "range": "p90 +3.3",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 85,
            "range": "p90 +1.6",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "1dfd1c22add721526cb1c3c379e376fb6aa8085c",
          "message": "test(client): run stress-ng's fstat and fpunch against a mount (#426)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T07:11:16Z",
          "tree_id": "faf0e94c5a5900557795cbcf8a81864ef18ece2f",
          "url": "https://github.com/andrewheberle/flarefs/commit/1dfd1c22add721526cb1c3c379e376fb6aa8085c"
        },
        "date": 1797405080000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4336.9,
            "range": "p90 +13.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1181.5,
            "range": "p90 +12.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 228.7,
            "range": "p90 +0.1",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 86.3,
            "range": "p90 +0.0",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "59a9473b7d3d066034e30c693d09edcbc453159c",
          "message": "fix(client): keep a file usable on Linux after it's unlinked while open (#427)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T09:17:21Z",
          "tree_id": "f0b71ea1de44334ed8f1964a675d670432f4adb7",
          "url": "https://github.com/andrewheberle/flarefs/commit/59a9473b7d3d066034e30c693d09edcbc453159c"
        },
        "date": 1797412645000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4337.1,
            "range": "p90 +9.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1200.5,
            "range": "p90 +7.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 222.7,
            "range": "p90 +0.3",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 78.4,
            "range": "p90 +0.3",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "982f7e4bf8233549f778f580e3ce5fe4b9a3ad82",
          "message": "test(server): budget what a large file's Commit costs (#430)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T10:44:34Z",
          "tree_id": "267801b41ce33f9ecc97712eb3d8799a3504a914",
          "url": "https://github.com/andrewheberle/flarefs/commit/982f7e4bf8233549f778f580e3ce5fe4b9a3ad82"
        },
        "date": 1797417878000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4331.7,
            "range": "p90 +9.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1201.8,
            "range": "p90 +1.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 225,
            "range": "p90 +2.2",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 84.1,
            "range": "p90 +0.9",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "28958e0ee19afed1320686ccfed06d9245981026",
          "message": "ci: stop the chown stressor and the scenario suite failing on timing (#431)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T11:14:23Z",
          "tree_id": "0806a42dc8c0b685858f9e503884def51f3a6138",
          "url": "https://github.com/andrewheberle/flarefs/commit/28958e0ee19afed1320686ccfed06d9245981026"
        },
        "date": 1797419667000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4327.8,
            "range": "p90 +3.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1200.7,
            "range": "p90 +16.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 222.4,
            "range": "p90 +1.6",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 78,
            "range": "p90 +0.4",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "773bebd944f8240f45da811316f5b53b0d093ee0",
          "message": "chore(deps): update dependency @cloudflare/vitest-plugin to v1.12.0 (#428)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-16T11:52:56Z",
          "tree_id": "26526d613f3e8a1b0814e07e1cdd16eab4f551a2",
          "url": "https://github.com/andrewheberle/flarefs/commit/773bebd944f8240f45da811316f5b53b0d093ee0"
        },
        "date": 1797421980000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4324.7,
            "range": "p90 +14.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1201.4,
            "range": "p90 +5.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 224.1,
            "range": "p90 +2.2",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 78.6,
            "range": "p90 +0.4",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "7781a2543126c4bfb97645ec26c4bb4660ca6c34",
          "message": "chore: enhance README with additional badges (#432)",
          "timestamp": "2026-12-16T12:05:10Z",
          "tree_id": "1e846233a79c80deee7168e6157d8e3433d6be09",
          "url": "https://github.com/andrewheberle/flarefs/commit/7781a2543126c4bfb97645ec26c4bb4660ca6c34"
        },
        "date": 1797422713000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4332.9,
            "range": "p90 +5.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1204,
            "range": "p90 +11.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 225.5,
            "range": "p90 +0.7",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 79.2,
            "range": "p90 +0.1",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "55f1b0fc75902bb961a03c0f0719af6facc70d69",
          "message": "chore(deps): update dependency wrangler to v4.174.0 (#429)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-16T12:05:33Z",
          "tree_id": "e124d8f3c0f125728fb05a89584416e360cd4b15",
          "url": "https://github.com/andrewheberle/flarefs/commit/55f1b0fc75902bb961a03c0f0719af6facc70d69"
        },
        "date": 1797422737000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4325.5,
            "range": "p90 +5.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1199.1,
            "range": "p90 +5.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 220.5,
            "range": "p90 +3.2",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 71.3,
            "range": "p90 +0.7",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "35becb5fd1540c2afc48724d9e1dc8ed9178a76b",
          "message": "docs: warn that writing a database from two machines can lose data (#437)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T14:15:48Z",
          "tree_id": "16d1cc654a6c8be79778d3701a1e94ab8e373503",
          "url": "https://github.com/andrewheberle/flarefs/commit/35becb5fd1540c2afc48724d9e1dc8ed9178a76b"
        },
        "date": 1797430552000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4339.1,
            "range": "p90 +15.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1204.2,
            "range": "p90 +5.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 228.2,
            "range": "p90 +0.1",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 77.2,
            "range": "p90 +2.0",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "009d5c3f2c644182127f8673b5a2214e51085894",
          "message": "feat(server): take service keys with the mcp scope at /mcp (#438)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T02:45:33Z",
          "tree_id": "8af2d7c72ae3949592a538b2e98f18ee5038d7c5",
          "url": "https://github.com/andrewheberle/flarefs/commit/009d5c3f2c644182127f8673b5a2214e51085894"
        },
        "date": 1797475537000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4344.1,
            "range": "p90 +2.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1212.7,
            "range": "p90 +19.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 226.7,
            "range": "p90 +1.1",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 78.3,
            "range": "p90 +0.7",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "f55ec31b0279f4874c5c11f710ccac516e05fe09",
          "message": "fix(client): fail an open file whose content another machine changed (#441)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T04:16:56Z",
          "tree_id": "d742a7bac397da648ddb3c016c3aeb89fdd63ab6",
          "url": "https://github.com/andrewheberle/flarefs/commit/f55ec31b0279f4874c5c11f710ccac516e05fe09"
        },
        "date": 1797481020000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4336.1,
            "range": "p90 +2.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1208.2,
            "range": "p90 +153.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 226.4,
            "range": "p90 +0.8",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 73,
            "range": "p90 +1.5",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "21ab407d855a3383e4b8dc8658097028033196c5",
          "message": "fix(server)!: let only one Session at a time have a file open for writing (#442)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T06:01:40Z",
          "tree_id": "81a1bb1d1a6c5693e2d9a5458d5cab202f955da2",
          "url": "https://github.com/andrewheberle/flarefs/commit/21ab407d855a3383e4b8dc8658097028033196c5"
        },
        "date": 1797487304000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4350.1,
            "range": "p90 +26.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1191.3,
            "range": "p90 +190.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 225.3,
            "range": "p90 +7.7",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 73.7,
            "range": "p90 +1.0",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "3b60b94f622b8e17248d53871a3633e5da1d014e",
          "message": "docs: record ADR 0044, a tray app that shows each mount and signs the user back in (#452)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T07:28:10Z",
          "tree_id": "09ac04ee6ed7cbfcd1f9394e21f556c1dd2f36ff",
          "url": "https://github.com/andrewheberle/flarefs/commit/3b60b94f622b8e17248d53871a3633e5da1d014e"
        },
        "date": 1797492493000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4329.1,
            "range": "p90 +11.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1201.4,
            "range": "p90 +8.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 223.4,
            "range": "p90 +3.6",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 74.5,
            "range": "p90 +0.1",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "248c8bb82e52c22e9c880d314ed563509a91278b",
          "message": "feat(server): renew a Session's sign-in over its WebSocket (#443)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T07:43:51Z",
          "tree_id": "879d075cb590e54d1bbd27c47ac6deb16bae31ee",
          "url": "https://github.com/andrewheberle/flarefs/commit/248c8bb82e52c22e9c880d314ed563509a91278b"
        },
        "date": 1797493435000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4332.2,
            "range": "p90 +1.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1209.9,
            "range": "p90 +13.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 223,
            "range": "p90 +0.2",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 72.1,
            "range": "p90 +0.7",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "86420a7797e89f82bb36073ba5353fcaf597140b",
          "message": "fix(client): fail a flush waiting on a Commit that went to a Conflicted copy (#455)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T09:10:55Z",
          "tree_id": "307cb773dc5459fc49bdc50cd8fd86be746393c9",
          "url": "https://github.com/andrewheberle/flarefs/commit/86420a7797e89f82bb36073ba5353fcaf597140b"
        },
        "date": 1797498659000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4521.3,
            "range": "p90 +0.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1193.7,
            "range": "p90 +157.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 224.9,
            "range": "p90 +11.8",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 98.9,
            "range": "p90 +49.5",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "4f6088fc5fc79b74868b01d2f5a86fb54675db46",
          "message": "feat(client): renew a Session's sign-in in place (#454)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T09:37:59Z",
          "tree_id": "f3bfac4bf50c57b2f45009d9bdf3b6a196b44d9d",
          "url": "https://github.com/andrewheberle/flarefs/commit/4f6088fc5fc79b74868b01d2f5a86fb54675db46"
        },
        "date": 1797500283000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4789.8,
            "range": "p90 +318.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1325.4,
            "range": "p90 +173.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 226,
            "range": "p90 +352.8",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 81.6,
            "range": "p90 +134.1",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "ebd447310dd7aa6853877afd9a02921f1c1a8e69",
          "message": "feat(web): renew a Session's sign-in through a Worker route (#456)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T10:42:01Z",
          "tree_id": "4a7a775b2523bbd41c70f169418afb6a4963b5b5",
          "url": "https://github.com/andrewheberle/flarefs/commit/ebd447310dd7aa6853877afd9a02921f1c1a8e69"
        },
        "date": 1797504126000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4507.5,
            "range": "p90 +208.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1204.8,
            "range": "p90 +66.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 225.8,
            "range": "p90 +6.4",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 75,
            "range": "p90 +13.6",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "737b08b4782226a47a5efa73e137eac94684666c",
          "message": "feat(server): keep a dropped Session's Handles for 90 s, and resume it on reconnect (#458)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T14:15:16Z",
          "tree_id": "667af49ba410c89f118347016579d19885d5b6d4",
          "url": "https://github.com/andrewheberle/flarefs/commit/737b08b4782226a47a5efa73e137eac94684666c"
        },
        "date": 1797516921000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4465.1,
            "range": "p90 +102.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1200.4,
            "range": "p90 +44.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 302.4,
            "range": "p90 +4.1",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 74.9,
            "range": "p90 +1.6",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "f92286b67a9912504e0e50a83d70f7c00c88b868",
          "message": "fix(client): rewinddir, long names and truncation times on Linux (#460)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T00:12:49Z",
          "tree_id": "dcca053e714b363d33d08bc3858ab874074120d1",
          "url": "https://github.com/andrewheberle/flarefs/commit/f92286b67a9912504e0e50a83d70f7c00c88b868"
        },
        "date": 1797552773000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4327.5,
            "range": "p90 +3.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1210.4,
            "range": "p90 +1.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 223.8,
            "range": "p90 +0.7",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 75.4,
            "range": "p90 +0.4",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "b907bc4ba3e94486efbe3825dabf42d3049de73d",
          "message": "fix: show a folder's new times after a name in it changes (#464)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T02:49:55Z",
          "tree_id": "0c71147a849fdf77544669d118d0970c8e0d634c",
          "url": "https://github.com/andrewheberle/flarefs/commit/b907bc4ba3e94486efbe3825dabf42d3049de73d"
        },
        "date": 1797562198000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4332,
            "range": "p90 +133.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1198.1,
            "range": "p90 +171.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 225.6,
            "range": "p90 +2.1",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 73.1,
            "range": "p90 +3.2",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "d03d48454dc4411cfce0847aa444dcaad7d701fe",
          "message": "test(client): record Renews in the order they were written (#467)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T03:49:14Z",
          "tree_id": "61510fc1e3bf131d3d00d59a85d71b013cd4e6ca",
          "url": "https://github.com/andrewheberle/flarefs/commit/d03d48454dc4411cfce0847aa444dcaad7d701fe"
        },
        "date": 1797565757000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4318.7,
            "range": "p90 +57.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1348.2,
            "range": "p90 +2.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 219.3,
            "range": "p90 +1.5",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 71.7,
            "range": "p90 +1.1",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "339930010+shrew-releaser[bot]@users.noreply.github.com",
            "name": "shrew-releaser[bot]",
            "username": "shrew-releaser[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "52873fb61f24bf6b08b557089e801ae141768cb9",
          "message": "chore(release): v0.7.0 (#413)\n\nCo-authored-by: shrew-releaser[bot] <339930010+shrew-releaser[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-18T04:15:40Z",
          "tree_id": "f7c75f4adbcb2638734c96e7257619a6ed7eb078",
          "url": "https://github.com/andrewheberle/flarefs/commit/52873fb61f24bf6b08b557089e801ae141768cb9"
        },
        "date": 1797567343000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4331.5,
            "range": "p90 +1.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1203.5,
            "range": "p90 +20.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 224.6,
            "range": "p90 +0.1",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 74.3,
            "range": "p90 +1.4",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
      },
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
          "id": "1727695dfc715f3eeae7abcb992572f8a5b1c407",
          "message": "ci(client): chart headline scenario times for the README (#474)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T06:54:28Z",
          "tree_id": "c7817bba565b44a6fb9c9381dcefbfa984adb794",
          "url": "https://github.com/andrewheberle/flarefs/commit/1727695dfc715f3eeae7abcb992572f8a5b1c407"
        },
        "date": 1797578248675,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4345.7,
            "range": "p90 +4.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1205.6,
            "range": "p90 +3.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 223.7,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 76.4,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "abc4ef519698665194b44ab915a11b354fa96923",
          "message": "ci(client): keep an action's history when its noisy mark changes (#476)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T08:29:42Z",
          "tree_id": "5123c5ef86d503217ad9561c8ee744b74f5eeffd",
          "url": "https://github.com/andrewheberle/flarefs/commit/abc4ef519698665194b44ab915a11b354fa96923"
        },
        "date": 1797583975378,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4321.4,
            "range": "p90 +4.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1210.9,
            "range": "p90 +3.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 223.9,
            "range": "p90 +2.6",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 76.5,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "b1f7d08a01bf0541228a7c4a8f43cb6bd2e151e1",
          "message": "chore(deps): group the MCP SDK's packages in Renovate (#477)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T08:36:33Z",
          "tree_id": "9e40643ada137dd713a1ed951fb8dacbe7bc3aed",
          "url": "https://github.com/andrewheberle/flarefs/commit/b1f7d08a01bf0541228a7c4a8f43cb6bd2e151e1"
        },
        "date": 1797584432116,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4345.9,
            "range": "p90 +5.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1208.4,
            "range": "p90 +148.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 225.4,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 72.4,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "258078a6d27020a57758df9a2da21ef3003667bd",
          "message": "fix(client): refuse an open for writing without waiting to log who has the file open (#475)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T16:57:44+08:00",
          "tree_id": "93ae40709a830a58ad7325a7005ff13121004c3a",
          "url": "https://github.com/andrewheberle/flarefs/commit/258078a6d27020a57758df9a2da21ef3003667bd"
        },
        "date": 1797585645287,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4339,
            "range": "p90 +5.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1196.4,
            "range": "p90 +7.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 279.5,
            "range": "p90 +109.7",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 73.5,
            "range": "p90 +1.9",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "cdce6cc91e58a2c9174ae68b1a6749b24b725c04",
          "message": "perf(server): check only the chunks a Commit's base Generation lacks (#481)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T10:17:34Z",
          "tree_id": "759ce4f63debe12b8ba4181e8e11067da3d47503",
          "url": "https://github.com/andrewheberle/flarefs/commit/cdce6cc91e58a2c9174ae68b1a6749b24b725c04"
        },
        "date": 1797590598728,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4429.3,
            "range": "p90 +40.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1207.5,
            "range": "p90 +6.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 225,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 69.5,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "a029a2de154fb996300352f755eaed2f68a8100a",
          "message": "perf(server): share extent pages between Generations (#482)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T11:57:40Z",
          "tree_id": "e8fa40165e77e4ab7262bf992c2ac40a7308ca29",
          "url": "https://github.com/andrewheberle/flarefs/commit/a029a2de154fb996300352f755eaed2f68a8100a"
        },
        "date": 1797596439661,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4340.9,
            "range": "p90 +25.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1204,
            "range": "p90 +25.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 226.9,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 72,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "3c1e81a475d4bb93c2979071ff1876b45019494b",
          "message": "perf(server): move stored extent lists to shared pages (#485)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T13:01:25Z",
          "tree_id": "20c1112d797c81fee273cb969066c8c849915dbf",
          "url": "https://github.com/andrewheberle/flarefs/commit/3c1e81a475d4bb93c2979071ff1876b45019494b"
        },
        "date": 1797600292597,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4339.1,
            "range": "p90 +4.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1199.9,
            "range": "p90 +149.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 223.3,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 68.6,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "35e0643b136ed22f73c826cb72c5345e40096d0a",
          "message": "fix(deps): update module github.com/coder/websocket to v1.8.17 (#483)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-18T22:03:53+08:00",
          "tree_id": "cd28a8c588d203323c7522c67fb185b00baf3d52",
          "url": "https://github.com/andrewheberle/flarefs/commit/35e0643b136ed22f73c826cb72c5345e40096d0a"
        },
        "date": 1797605314210,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4334.3,
            "range": "p90 +20.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1208.4,
            "range": "p90 +10.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 225.8,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 68.8,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "e655d22764a9b37712b6904ab478916c46f3e05a",
          "message": "fix(deps): update mcp typescript sdk to v2.6.0 (#479)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-18T22:04:13+08:00",
          "tree_id": "cdfabcec296fc2df71c2a4cf50d0d41a8919694c",
          "url": "https://github.com/andrewheberle/flarefs/commit/e655d22764a9b37712b6904ab478916c46f3e05a"
        },
        "date": 1797605947326,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4424.5,
            "range": "p90 +151.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1200.9,
            "range": "p90 +20.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 224.8,
            "range": "p90 +2.0",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 69.4,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "1e1253841e6221b00187e0647d16b68afb68db12",
          "message": "chore(deps): update dependency @playwright/test to v1.66.1 (#465)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-18T22:04:33+08:00",
          "tree_id": "062574b62118e9728a74d1284760bad684d7edfa",
          "url": "https://github.com/andrewheberle/flarefs/commit/1e1253841e6221b00187e0647d16b68afb68db12"
        },
        "date": 1797606146750,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4340.8,
            "range": "p90 +51.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1215.5,
            "range": "p90 +146.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 225.3,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 71.2,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "242d73e10c5e8429ef3469bec9718e360d21cd9b",
          "message": "feat(server): accept Commits that send only the extents that changed (#487)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T14:28:18Z",
          "tree_id": "4cdd34f6f379e47bccc8b843c5905889e3e0bf46",
          "url": "https://github.com/andrewheberle/flarefs/commit/242d73e10c5e8429ef3469bec9718e360d21cd9b"
        },
        "date": 1797607278575,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4325.3,
            "range": "p90 +3.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1191.2,
            "range": "p90 +165.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 218.2,
            "range": "p90 +3.5",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 69.2,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "5f946ef84dc7651f94cebfb1ba97e2aa28e51bb0",
          "message": "fix(deps): update dependency @cloudflare/workers-oauth-provider to v1.5.0 (#463)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-18T23:10:39+08:00",
          "tree_id": "987509860acac9c7ab7dd838ceb22e7b3d859665",
          "url": "https://github.com/andrewheberle/flarefs/commit/5f946ef84dc7651f94cebfb1ba97e2aa28e51bb0"
        },
        "date": 1797608350494,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4345.6,
            "range": "p90 +3.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1192.9,
            "range": "p90 +5.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 224.6,
            "range": "p90 +4.0",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 73,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "574a8a72c96007859107c841e2353e6da696c9e7",
          "message": "chore(deps): update dependency @cloudflare/vitest-plugin to v1.13.0 (#439)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-18T23:14:30+08:00",
          "tree_id": "15e2e5773f48635d572d925e6262efab4c12d4bb",
          "url": "https://github.com/andrewheberle/flarefs/commit/574a8a72c96007859107c841e2353e6da696c9e7"
        },
        "date": 1797608926974,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4345.5,
            "range": "p90 +18.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1205.6,
            "range": "p90 +8.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 225.8,
            "range": "p90 +2.6",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 72.4,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "2d8362ff4b6259c354a44b036d20adbc6ece5e58",
          "message": "perf(client): send only the extents that changed in a Commit (#489)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T15:55:31Z",
          "tree_id": "4f08b2b1e4b32d112841f266d46efd62d8a0a383",
          "url": "https://github.com/andrewheberle/flarefs/commit/2d8362ff4b6259c354a44b036d20adbc6ece5e58"
        },
        "date": 1797610815037,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4337,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1199.7,
            "range": "p90 +179.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 227,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 61.4,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "7a4434bd9a1ba04a6f0cf44c7a4229ac9af84f70",
          "message": "perf: read only what changed in a file's extents since the client's copy (#490)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T01:12:09Z",
          "tree_id": "b6ae7ff44bd519eadeb3929cbfaa060a6f7f1f93",
          "url": "https://github.com/andrewheberle/flarefs/commit/7a4434bd9a1ba04a6f0cf44c7a4229ac9af84f70"
        },
        "date": 1797644175924,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4334.2,
            "range": "p90 +6.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1213.9,
            "range": "p90 +103.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 223.4,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 63.6,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "392b27a7c94155a03922f6ce4b1cea12cf704ec0",
          "message": "feat: give a Volume an Incarnation, and react in the client when a Rollback changes it (#493)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T04:01:46Z",
          "tree_id": "8c928901849de66cef2ede02c3544c3304cb1768",
          "url": "https://github.com/andrewheberle/flarefs/commit/392b27a7c94155a03922f6ce4b1cea12cf704ec0"
        },
        "date": 1797654371421,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4338.1,
            "range": "p90 +5.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1212.6,
            "range": "p90 +157.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 226.4,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 62.1,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "fc3b3b2c081c0e0895e67458d02b3b90244381b3",
          "message": "feat(server): let the operator roll a Volume back to a moment in the last 30 days (#495)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T05:50:20Z",
          "tree_id": "039bb779cd3446b0322e1a5de915ccf44ed4c372",
          "url": "https://github.com/andrewheberle/flarefs/commit/fc3b3b2c081c0e0895e67458d02b3b90244381b3"
        },
        "date": 1797660848001,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4334.5,
            "range": "p90 +69.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1190.9,
            "range": "p90 +163.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 222.7,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 59.9,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "0ade5c4ba7383e89fbcd123affaf44ec18f8bdba",
          "message": "feat(server): export a Volume, sealed, for Backups (#497)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T07:48:07Z",
          "tree_id": "42ec23ffadc46e09ae131b32292801083e582121",
          "url": "https://github.com/andrewheberle/flarefs/commit/0ade5c4ba7383e89fbcd123affaf44ec18f8bdba"
        },
        "date": 1797667945961,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4341.7,
            "range": "p90 +6.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1194.7,
            "range": "p90 +20.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 224.8,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 61.6,
            "range": "p90 +7.0",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "058b71e60d517407309203c05a2fc4461641f758",
          "message": "chore(deps): update debian:trixie docker digest to a6a49c7 (#494)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-19T16:16:59+08:00",
          "tree_id": "17dc5edee46017ed31f734738af1e288fd4c2fc3",
          "url": "https://github.com/andrewheberle/flarefs/commit/058b71e60d517407309203c05a2fc4461641f758"
        },
        "date": 1797669960626,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4338.2,
            "range": "p90 +14.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1194.3,
            "range": "p90 +14.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 226,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 62,
            "range": "p90 +3.0",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "c20a882f291a6dfb291725c588c781df29349c5d",
          "message": "chore(deps): update actions/create-github-app-token action to v3.5.0 (#492)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-19T16:17:26+08:00",
          "tree_id": "91def05078617b68aeb5c9f8b8f3c48e5c2ccab2",
          "url": "https://github.com/andrewheberle/flarefs/commit/c20a882f291a6dfb291725c588c781df29349c5d"
        },
        "date": 1797669989835,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4343.2,
            "range": "p90 +7.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1196.8,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 222.9,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 60.1,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "5018104982655bfde9cdd3a81b93e1d7c4407474",
          "message": "chore(deps): update googleapis/release-please-action action to v5.0.4 (#491)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-19T16:17:58+08:00",
          "tree_id": "4bab545e9fc03a1980fda40427992182a1841a42",
          "url": "https://github.com/andrewheberle/flarefs/commit/5018104982655bfde9cdd3a81b93e1d7c4407474"
        },
        "date": 1797670168784,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4376.5,
            "range": "p90 +326.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1197.2,
            "range": "p90 +37.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 225.8,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 60.1,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "89f63bdc65b20fd3a4491f56fab8499a83f0dd4e",
          "message": "feat(client): take Backups of a Volume into a local folder (#498)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T09:17:07Z",
          "tree_id": "ba3df52e072678c36319d435e1da3cd15577877b",
          "url": "https://github.com/andrewheberle/flarefs/commit/89f63bdc65b20fd3a4491f56fab8499a83f0dd4e"
        },
        "date": 1797673297471,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4336.6,
            "range": "p90 +2.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1199.3,
            "range": "p90 +151.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 221.7,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 60.3,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "4a7536a25251958ee4ef9c7506e3ba6679973d64",
          "message": "feat(client): schedule Backups with systemd units and a container image (#500)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T09:56:28Z",
          "tree_id": "0d24f788b364c35182aefda7053e2766621397e2",
          "url": "https://github.com/andrewheberle/flarefs/commit/4a7536a25251958ee4ef9c7506e3ba6679973d64"
        },
        "date": 1797675660042,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4346.1,
            "range": "p90 +15.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1199.1,
            "range": "p90 +10.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 224.8,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 62.2,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "bfa61c9631e4ceee04520b8fc8e1b551674a75a9",
          "message": "docs: settle restoring files from a Backup, and repairing lost chunks (#502)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T18:03:58+08:00",
          "tree_id": "68f1d5a15359f92c0c3dc4cfc9169304440720e6",
          "url": "https://github.com/andrewheberle/flarefs/commit/bfa61c9631e4ceee04520b8fc8e1b551674a75a9"
        },
        "date": 1797676087162,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4320.9,
            "range": "p90 +11.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1185.3,
            "range": "p90 +11.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 220.2,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 58.9,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "2bac1addd38fe162dbfd2d619776309a234da4a0",
          "message": "feat(client): list the snapshots and files in a Backup (#503)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T11:05:38Z",
          "tree_id": "81ba609364b517bfeb447a9fb6dd885b05ba5ada",
          "url": "https://github.com/andrewheberle/flarefs/commit/2bac1addd38fe162dbfd2d619776309a234da4a0"
        },
        "date": 1797679779275,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4330.3,
            "range": "p90 +8.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1204.7,
            "range": "p90 +120.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 224.7,
            "range": "p90 +2.2",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 60.9,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "71afd0a0cf7ccf29b344486b1ee50692b6b568a3",
          "message": "test(client): hold a chunk request from the server until its cost has nearly passed (#518)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T12:03:19Z",
          "tree_id": "1ba62589bb55c2a75cf522e353cc84edc42758f9",
          "url": "https://github.com/andrewheberle/flarefs/commit/71afd0a0cf7ccf29b344486b1ee50692b6b568a3"
        },
        "date": 1797683269465,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4338.6,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1185,
            "range": "p90 +22.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 221.2,
            "range": "p90 +3.6",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 60.4,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "bef7f8505286fd835e99fcbf704d3100cfe2ae84",
          "message": "feat(client): restore files from a Backup to a local folder (#517)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T12:20:36Z",
          "tree_id": "ee723e5ee04326cd09dd767719162dc27f68bac6",
          "url": "https://github.com/andrewheberle/flarefs/commit/bef7f8505286fd835e99fcbf704d3100cfe2ae84"
        },
        "date": 1797684408625,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4335,
            "range": "p90 +238.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1212.8,
            "range": "p90 +5.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 225.9,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 61.4,
            "range": "p90 +3.5",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "b0447658ff28227f6ade20fa170da25ed6f653b1",
          "message": "docs: settle Chunk passes for chunk requests (ADR 0046) (#522)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T20:30:10+08:00",
          "tree_id": "77d7e4aeb949564a597a7bb99aefef66af8b5cad",
          "url": "https://github.com/andrewheberle/flarefs/commit/b0447658ff28227f6ade20fa170da25ed6f653b1"
        },
        "date": 1797684951278,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4335.7,
            "range": "p90 +34.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1207.5,
            "range": "p90 +4.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 230,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 59.3,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "98ae883759fad2c03da1ba342c40a177a2e09c87",
          "message": "test(client): recalibrate the common proxy profile's upload cost (#521)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T12:36:43Z",
          "tree_id": "10d365f88647bab27c51888fe00fd81821bf5b17",
          "url": "https://github.com/andrewheberle/flarefs/commit/98ae883759fad2c03da1ba342c40a177a2e09c87"
        },
        "date": 1797685226713,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4332.5,
            "range": "p90 +11.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1000.9,
            "range": "p90 +131.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 225.6,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 62.6,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "3e2140b51baa6c456d50359a94ff7b4dcd592768",
          "message": "chore(deps): update golangci/golangci-lint-action action to v10 (#520)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-19T21:20:01+08:00",
          "tree_id": "af31372cb09d639e8575e1d2b2d90723a1fd9695",
          "url": "https://github.com/andrewheberle/flarefs/commit/3e2140b51baa6c456d50359a94ff7b4dcd592768"
        },
        "date": 1797687867106,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4337.6,
            "range": "p90 +13.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 996,
            "range": "p90 +20.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 226.5,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 63.1,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "c582eb2fe80f754fce735d5606f8345d185a47e3",
          "message": "fix(server): answer a client's WebSocket close (#525)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T14:39:59Z",
          "tree_id": "aa6f1c958e104a5e349ea6bebb6afe36e29d7232",
          "url": "https://github.com/andrewheberle/flarefs/commit/c582eb2fe80f754fce735d5606f8345d185a47e3"
        },
        "date": 1797692252228,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4331.6,
            "range": "p90 +1.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1003.7,
            "range": "p90 +143.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 221.6,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 60,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "2601888364c436567729a3331df377eabce55fe6",
          "message": "feat(server): authorize chunk requests by a Chunk pass, without KV (#524)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T15:06:54Z",
          "tree_id": "3200cbe1db0f89d0bcb4b361e94ba8b66d58f95c",
          "url": "https://github.com/andrewheberle/flarefs/commit/2601888364c436567729a3331df377eabce55fe6"
        },
        "date": 1797693932503,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4332.4,
            "range": "p90 +9.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1003.8,
            "range": "p90 +153.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 221.2,
            "range": "p90 +3.2",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 60.5,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "f0046d0368b68bd19ad1426df8944c4b37ef5ab8",
          "message": "feat(client): restore a whole Volume with flarefs restore --to-volume (#526)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-20T05:41:01+08:00",
          "tree_id": "b77fc7ac363067886d2da74c30ea87567dfcdef2",
          "url": "https://github.com/andrewheberle/flarefs/commit/f0046d0368b68bd19ad1426df8944c4b37ef5ab8"
        },
        "date": 1797717499349,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4329.8,
            "range": "p90 +6.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1003.9,
            "range": "p90 +176.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 225.1,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 62.8,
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
          "id": "b237787cde0f79b195a373f50bd388bf0139725b",
          "message": "test(client): draw the integration proxy's delays with jitter (#397)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T03:04:14Z",
          "tree_id": "d3feadd641fe2d5ab251e51be90f4cb9ea43c911",
          "url": "https://github.com/andrewheberle/flarefs/commit/b237787cde0f79b195a373f50bd388bf0139725b"
        },
        "date": 1797303859000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 494.7,
            "range": "p90 +20.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 218.1,
            "range": "p90 +0.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 109.5,
            "range": "p90 +2.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.2,
            "range": "p90 +0.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 218.6,
            "range": "p90 +0.6",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 55.7,
            "range": "p90 +0.9",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.8,
            "range": "p90 +23.5",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1020.7,
            "range": "p90 +2.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 605.9,
            "range": "p90 +0.8",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 55.8,
            "range": "p90 +0.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 665,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 55.7,
            "range": "p90 +2.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 606,
            "range": "p90 +13.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 237.4,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 346.4,
            "range": "p90 +2.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 608.1,
            "range": "p90 +5.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1110.3,
            "range": "p90 +12.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 221.1,
            "range": "p90 +3.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 222.7,
            "range": "p90 +58.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 657.6,
            "range": "p90 +1.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 54.5,
            "range": "p90 +2.1",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "72304b12a9139e49e1c210574929d7c0e1711bf1",
          "message": "docs: describe FlareFS as a beta in the README's status (#398)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T03:09:19Z",
          "tree_id": "501138a303d4a4f471859238f61c69145ff5e25c",
          "url": "https://github.com/andrewheberle/flarefs/commit/72304b12a9139e49e1c210574929d7c0e1711bf1"
        },
        "date": 1797304162000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 497.8,
            "range": "p90 +22.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 223,
            "range": "p90 +2.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 112.4,
            "range": "p90 +14.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.4,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 220.4,
            "range": "p90 +2.4",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 56.3,
            "range": "p90 +0.5",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.8,
            "range": "p90 +0.6",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1035.8,
            "range": "p90 +2.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 612.3,
            "range": "p90 +1.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 57.7,
            "range": "p90 +1.6",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 670.9,
            "range": "p90 +17.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 57.3,
            "range": "p90 +0.7",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 612.3,
            "range": "p90 +9.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 239.7,
            "range": "p90 +0.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 349.4,
            "range": "p90 +1.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 623,
            "range": "p90 +5.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1131.4,
            "range": "p90 +21.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 227,
            "range": "p90 +2.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 227.9,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 664.4,
            "range": "p90 +23.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 56,
            "range": "p90 +0.4",
            "extra": "9 runs, warm cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "753265d9557dab7104c9a2ced686fef24ad81eee",
          "message": "chore(deps): update dependency typescript-eslint to v8.76.0 (#392)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-15T04:00:13Z",
          "tree_id": "b8bdfcb3737d9c637715182d87024c3b2e5ae5e4",
          "url": "https://github.com/andrewheberle/flarefs/commit/753265d9557dab7104c9a2ced686fef24ad81eee"
        },
        "date": 1797307217000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 498.4,
            "range": "p90 +16.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 225.4,
            "range": "p90 +11.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 113.1,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 55.1,
            "range": "p90 +0.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 222.9,
            "range": "p90 +1.3",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 56.9,
            "range": "p90 +0.4",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.8,
            "range": "p90 +1.7",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.4",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1034.5,
            "range": "p90 +2.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 614.6,
            "range": "p90 +0.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 58.2,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 671.8,
            "range": "p90 +2.8",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 57.8,
            "range": "p90 +1.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 613.1,
            "range": "p90 +24.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 239.2,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 350.1,
            "range": "p90 +1.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 622.4,
            "range": "p90 +11.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1137.7,
            "range": "p90 +33.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 227.1,
            "range": "p90 +1.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 229.2,
            "range": "p90 +1.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 662.6,
            "range": "p90 +2.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 56,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "460c13a20e71d4403dceb8d3d2286b30f5972368",
          "message": "feat(server): give a Volume a size, and count and push its Used space (#399)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T04:33:58Z",
          "tree_id": "70975ac6573ee5edce1012722ca0e16eb6a5cfe0",
          "url": "https://github.com/andrewheberle/flarefs/commit/460c13a20e71d4403dceb8d3d2286b30f5972368"
        },
        "date": 1797309242000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 496.1,
            "range": "p90 +24.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 219.5,
            "range": "p90 +2.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 110.5,
            "range": "p90 +0.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.4,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 220,
            "range": "p90 +1.9",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 55.9,
            "range": "p90 +0.2",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.2,
            "range": "p90 +0.7",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1025.7,
            "range": "p90 +0.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 608.1,
            "range": "p90 +0.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 56.4,
            "range": "p90 +1.5",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 666.7,
            "range": "p90 +14.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 55.6,
            "range": "p90 +0.8",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 609.1,
            "range": "p90 +12.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 238.7,
            "range": "p90 +13.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 347.2,
            "range": "p90 +1.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 613.5,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1118.7,
            "range": "p90 +7.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 223.5,
            "range": "p90 +1.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 226.2,
            "range": "p90 +0.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 660.4,
            "range": "p90 +44.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 55.5,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "22bd00f245a2b756fa21ceb746b05a56843d6eb8",
          "message": "docs: describe FlareFS as a multi-user file system on Workers, Durable Objects and R2 (#401)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T07:29:45Z",
          "tree_id": "0c6323aa6667e351de384a4bbb13fc9a42cb04ed",
          "url": "https://github.com/andrewheberle/flarefs/commit/22bd00f245a2b756fa21ceb746b05a56843d6eb8"
        },
        "date": 1797319788000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 496.9,
            "range": "p90 +2.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 222.5,
            "range": "p90 +1.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 111.9,
            "range": "p90 +78.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.8,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 220.5,
            "range": "p90 +2.5",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 56.6,
            "range": "p90 +0.3",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.4,
            "range": "p90 +1.3",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1025.3,
            "range": "p90 +5.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 609.3,
            "range": "p90 +1.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 239,
            "range": "p90 +3.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 349.5,
            "range": "p90 +1.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 613.8,
            "range": "p90 +1.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1129.4,
            "range": "p90 +41.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 225.4,
            "range": "p90 +4.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 226.2,
            "range": "p90 +1.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 657.4,
            "range": "p90 +20.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 56,
            "range": "p90 +0.1",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "a6efffd082a061836aa4e95ee6915d5455e349b4",
          "message": "feat(client): show a Volume's free space and refuse growth past its size (#400)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T07:32:07Z",
          "tree_id": "7bac39b315f60bb1f35a668bd5ada4081a51d203",
          "url": "https://github.com/andrewheberle/flarefs/commit/a6efffd082a061836aa4e95ee6915d5455e349b4"
        },
        "date": 1797319931000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 496.1,
            "range": "p90 +1.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 223.5,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 111.6,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.6,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 220.9,
            "range": "p90 +1.2",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 56.4,
            "range": "p90 +0.6",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 109.2,
            "range": "p90 +0.8",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.3",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1027.3,
            "range": "p90 +4.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 609.7,
            "range": "p90 +1.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 56.4,
            "range": "p90 +1.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 668.4,
            "range": "p90 +0.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 56.9,
            "range": "p90 +0.5",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 610.4,
            "range": "p90 +5.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 239.4,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 347.8,
            "range": "p90 +3.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 613.3,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1123.1,
            "range": "p90 +2.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 222.7,
            "range": "p90 +3.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 224.7,
            "range": "p90 +2.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 658.5,
            "range": "p90 +0.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 55.3,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "339930010+shrew-releaser[bot]@users.noreply.github.com",
            "name": "shrew-releaser[bot]",
            "username": "shrew-releaser[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "bc41022d97b3cbcaa454b60b32f2ed7072ee926d",
          "message": "chore(release): v0.6.0 (#374)\n\nCo-authored-by: shrew-releaser[bot] <339930010+shrew-releaser[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-15T08:14:10Z",
          "tree_id": "bc8a3196aa51485102b87e22a52bf36892cf2516",
          "url": "https://github.com/andrewheberle/flarefs/commit/bc41022d97b3cbcaa454b60b32f2ed7072ee926d"
        },
        "date": 1797322453000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 498.3,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 222.7,
            "range": "p90 +1.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 112.7,
            "range": "p90 +1.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 55.1,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 221.3,
            "range": "p90 +2.3",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 57.4,
            "range": "p90 +0.3",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 109.6,
            "range": "p90 +0.8",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.5",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1027.5,
            "range": "p90 +26.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 610.4,
            "range": "p90 +8.6",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 58.3,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 672.4,
            "range": "p90 +0.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 58.6,
            "range": "p90 +1.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 613,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 240.3,
            "range": "p90 +18.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 350.1,
            "range": "p90 +1.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 623.3,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1128.1,
            "range": "p90 +13.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 228.2,
            "range": "p90 +1.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 227.7,
            "range": "p90 +5.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 660,
            "range": "p90 +0.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 55.9,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "b6959fcc0b09f85270b6ffb8c724c54a0e03d2b1",
          "message": "test(client): run stress-ng against a mount in a non-gating posix job (#405)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T10:56:44Z",
          "tree_id": "b6d6875fc5e4dd536a0864e7dc63b5fa0d52b8b9",
          "url": "https://github.com/andrewheberle/flarefs/commit/b6959fcc0b09f85270b6ffb8c724c54a0e03d2b1"
        },
        "date": 1797332208000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 497.3,
            "range": "p90 +20.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 223.9,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 113.2,
            "range": "p90 +2.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.9,
            "range": "p90 +1.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 221.2,
            "range": "p90 +0.2",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 55.9,
            "range": "p90 +2.9",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 109,
            "range": "p90 +0.7",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1036.8,
            "range": "p90 +0.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 611,
            "range": "p90 +3.5",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 57.6,
            "range": "p90 +0.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 674.4,
            "range": "p90 +21.6",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 57.8,
            "range": "p90 +1.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 612.1,
            "range": "p90 +19.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 239.3,
            "range": "p90 +2.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 350.5,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 624.5,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1142.7,
            "range": "p90 +80.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 231.3,
            "range": "p90 +2.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 230.6,
            "range": "p90 +0.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 664.5,
            "range": "p90 +13.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 56.3,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "8770812b7444766152687ecfbc710dff39fffe82",
          "message": "test(client): run pjdfstest against a mount in the posix job (#408)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T12:03:54Z",
          "tree_id": "08ee0f862d3cf20bd705bd11d76ae165e869c62e",
          "url": "https://github.com/andrewheberle/flarefs/commit/8770812b7444766152687ecfbc710dff39fffe82"
        },
        "date": 1797336238000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 499.1,
            "range": "p90 +22.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 225.5,
            "range": "p90 +2.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 113.5,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.8,
            "range": "p90 +1.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 224.5,
            "range": "p90 +10.0",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 57.1,
            "range": "p90 +4.3",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 110.1,
            "range": "p90 +1.5",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1037,
            "range": "p90 +1.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 629.3,
            "range": "p90 +1.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 58.3,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 682.2,
            "range": "p90 +6.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 58.5,
            "range": "p90 +2.6",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 616.8,
            "range": "p90 +19.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 240.2,
            "range": "p90 +1.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 351.6,
            "range": "p90 +3.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 623.9,
            "range": "p90 +8.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1150,
            "range": "p90 +28.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 232.3,
            "range": "p90 +2.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 230.6,
            "range": "p90 +2.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 662.5,
            "range": "p90 +0.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 56.6,
            "range": "p90 +0.3",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "45c5eea12dfd4c2d9587504ad4288a348d66ffc5",
          "message": "test(client): run winfsp-tests against a mount in a posix (windows) job (#409)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T13:09:56Z",
          "tree_id": "67676db112900898b3dc074b1d9b1cd69e73c0f6",
          "url": "https://github.com/andrewheberle/flarefs/commit/45c5eea12dfd4c2d9587504ad4288a348d66ffc5"
        },
        "date": 1797340200000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 496.4,
            "range": "p90 +17.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 219.4,
            "range": "p90 +1.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 110.7,
            "range": "p90 +1.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.5,
            "range": "p90 +0.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 219.7,
            "range": "p90 +1.0",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 56.1,
            "range": "p90 +0.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.2,
            "range": "p90 +0.3",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1029.8,
            "range": "p90 +4.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 608.4,
            "range": "p90 +1.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 56.4,
            "range": "p90 +0.5",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 667.7,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 55.8,
            "range": "p90 +1.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 608,
            "range": "p90 +16.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 238.8,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 347.3,
            "range": "p90 +10.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 614,
            "range": "p90 +2.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1127.4,
            "range": "p90 +46.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 223.8,
            "range": "p90 +5.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 225.8,
            "range": "p90 +1.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 661.6,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 55.2,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "b48fed8fcb641ad95cf9e754fee65d3e8c184c06",
          "message": "chore(deps): update dependency vite to v8.4.4 (#410)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-15T13:20:42Z",
          "tree_id": "6df2db25b478b0d914cd20594bcac4f3b121ce2b",
          "url": "https://github.com/andrewheberle/flarefs/commit/b48fed8fcb641ad95cf9e754fee65d3e8c184c06"
        },
        "date": 1797340845000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 500.3,
            "range": "p90 +24.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 225.6,
            "range": "p90 +11.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 114,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.6,
            "range": "p90 +1.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 223.1,
            "range": "p90 +2.3",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 57.3,
            "range": "p90 +0.4",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.9,
            "range": "p90 +0.9",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.5",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1038.4,
            "range": "p90 +0.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 614.8,
            "range": "p90 +4.5",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 58.4,
            "range": "p90 +3.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 677.9,
            "range": "p90 +24.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 58.1,
            "range": "p90 +0.6",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 614.3,
            "range": "p90 +2.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 239.6,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 351,
            "range": "p90 +1.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 624.9,
            "range": "p90 +3.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1146.6,
            "range": "p90 +18.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 231.9,
            "range": "p90 +5.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 229.7,
            "range": "p90 +2.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 664.6,
            "range": "p90 +15.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 56.5,
            "range": "p90 +0.4",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "a21165430d252adce853b53c710b5197043d392d",
          "message": "fix(client): keep an allocation size asked for on Windows (#412)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T14:27:56Z",
          "tree_id": "358dd9199b4b6753d0f91c1384d7aa6ea89583dd",
          "url": "https://github.com/andrewheberle/flarefs/commit/a21165430d252adce853b53c710b5197043d392d"
        },
        "date": 1797344880000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 505.1,
            "range": "p90 +19.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 231.4,
            "range": "p90 +36.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 114.9,
            "range": "p90 +5.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 55.6,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 225.1,
            "range": "p90 +3.8",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 58.3,
            "range": "p90 +0.6",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 110.8,
            "range": "p90 +2.3",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.5",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1038,
            "range": "p90 +6.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 618,
            "range": "p90 +25.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 59.8,
            "range": "p90 +1.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 676.6,
            "range": "p90 +8.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 57.1,
            "range": "p90 +1.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 619.7,
            "range": "p90 +13.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 241.3,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 353.2,
            "range": "p90 +3.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 629.7,
            "range": "p90 +17.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1163.9,
            "range": "p90 +15.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 234.3,
            "range": "p90 +4.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 231.1,
            "range": "p90 +1.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 670.9,
            "range": "p90 +11.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 57.6,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "2c1b23b2d113b5844f8df97f1b63734cd0300739",
          "message": "docs: a Session renews its sign-in in place (ADR 0041) (#415)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T00:40:21Z",
          "tree_id": "e4c3a8c1c64f8968fe7e3ea189c007ca8294c130",
          "url": "https://github.com/andrewheberle/flarefs/commit/2c1b23b2d113b5844f8df97f1b63734cd0300739"
        },
        "date": 1797381624000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 496.6,
            "range": "p90 +28.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 221.5,
            "range": "p90 +2.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 111.5,
            "range": "p90 +1.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.4,
            "range": "p90 +0.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 221.8,
            "range": "p90 +1.2",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 56.2,
            "range": "p90 +0.6",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 109.3,
            "range": "p90 +0.7",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.3",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1027.5,
            "range": "p90 +1.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 609,
            "range": "p90 +1.8",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 57.1,
            "range": "p90 +0.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 668.5,
            "range": "p90 +2.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 56.1,
            "range": "p90 +0.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 611,
            "range": "p90 +2.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 238.9,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 348.8,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 613.5,
            "range": "p90 +2.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1125.1,
            "range": "p90 +63.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 227.2,
            "range": "p90 +61.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 226.8,
            "range": "p90 +0.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 657.8,
            "range": "p90 +3.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 55.7,
            "range": "p90 +3.4",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "f96115ab0c82c03ff4f37fa8272c3627295a9e5f",
          "message": "chore(docs): change whats allowed for PR descriptions (#419)",
          "timestamp": "2026-12-16T01:20:18Z",
          "tree_id": "4039c1f1d063e3d7a84dd3b518944acc57a59ab5",
          "url": "https://github.com/andrewheberle/flarefs/commit/f96115ab0c82c03ff4f37fa8272c3627295a9e5f"
        },
        "date": 1797384021000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 497.4,
            "range": "p90 +13.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 221.5,
            "range": "p90 +20.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 111.8,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.8,
            "range": "p90 +0.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 221,
            "range": "p90 +0.5",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 56.5,
            "range": "p90 +1.0",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.6,
            "range": "p90 +0.7",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.4",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1027.9,
            "range": "p90 +5.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 608.9,
            "range": "p90 +1.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 57.5,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 669.8,
            "range": "p90 +3.5",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 58,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 611.1,
            "range": "p90 +20.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 239.7,
            "range": "p90 +1.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 349.1,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 618.2,
            "range": "p90 +2.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1126.6,
            "range": "p90 +10.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 226.8,
            "range": "p90 +7.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 227.2,
            "range": "p90 +0.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 661.7,
            "range": "p90 +1.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 56.1,
            "range": "p90 +0.2",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "0649cb7328026a578928d809cba41e1ab08f151c",
          "message": "docs: a file has one name (ADR 0042) (#422)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T01:58:10Z",
          "tree_id": "e08b4aaa48d2ea98bb086f848afd8004c4a5e22b",
          "url": "https://github.com/andrewheberle/flarefs/commit/0649cb7328026a578928d809cba41e1ab08f151c"
        },
        "date": 1797386293000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 495.8,
            "range": "p90 +3.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 219.6,
            "range": "p90 +9.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 110.1,
            "range": "p90 +5.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.5,
            "range": "p90 +3.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 221,
            "range": "p90 +0.3",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 56,
            "range": "p90 +0.7",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.6,
            "range": "p90 +0.4",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.3",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1026.2,
            "range": "p90 +1.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 608.3,
            "range": "p90 +0.6",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 56.7,
            "range": "p90 +0.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 664.4,
            "range": "p90 +0.8",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 57.4,
            "range": "p90 +8.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 609.2,
            "range": "p90 +6.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 239.5,
            "range": "p90 +4.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 349,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 613.7,
            "range": "p90 +2.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1125,
            "range": "p90 +27.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 225.9,
            "range": "p90 +40.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 227.1,
            "range": "p90 +6.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 658,
            "range": "p90 +13.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 55.5,
            "range": "p90 +2.5",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "8e404fff2cfbf6bb964e9956d459e8d0b9e3723e",
          "message": "chore: add runing file (#418)",
          "timestamp": "2026-12-16T02:19:28Z",
          "tree_id": "e3d861dd1026550b2b964f60a1e2680540fd7bc5",
          "url": "https://github.com/andrewheberle/flarefs/commit/8e404fff2cfbf6bb964e9956d459e8d0b9e3723e"
        },
        "date": 1797387574000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 497.8,
            "range": "p90 +16.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 223.4,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 112.2,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.9,
            "range": "p90 +0.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 222.2,
            "range": "p90 +0.6",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 56.7,
            "range": "p90 +0.3",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.7,
            "range": "p90 +0.7",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.4",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1037.9,
            "range": "p90 +20.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 612.5,
            "range": "p90 +2.6",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 58.1,
            "range": "p90 +0.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 669.6,
            "range": "p90 +3.6",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 57.7,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 610,
            "range": "p90 +8.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 239.5,
            "range": "p90 +1.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 349.1,
            "range": "p90 +5.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 621.3,
            "range": "p90 +2.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1131.7,
            "range": "p90 +8.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 228,
            "range": "p90 +34.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 227.9,
            "range": "p90 +0.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 675.9,
            "range": "p90 +4.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 55.8,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "466ec088c93793e6c29e35e13b5fa0f350d69aab",
          "message": "feat(web): leave hidden files and dotfiles out of listings (#423)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T02:27:00Z",
          "tree_id": "c8e78756345caea618d86ed27f8b77eef04751d0",
          "url": "https://github.com/andrewheberle/flarefs/commit/466ec088c93793e6c29e35e13b5fa0f350d69aab"
        },
        "date": 1797388024000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 497.8,
            "range": "p90 +19.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 224.2,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 111.9,
            "range": "p90 +2.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.6,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 222,
            "range": "p90 +1.4",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 56.7,
            "range": "p90 +0.6",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 109,
            "range": "p90 +0.5",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.4",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1035.7,
            "range": "p90 +0.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 615.3,
            "range": "p90 +0.8",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 58.3,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 675.6,
            "range": "p90 +13.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 57.5,
            "range": "p90 +0.8",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 613.3,
            "range": "p90 +23.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 239.6,
            "range": "p90 +13.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 351.2,
            "range": "p90 +1.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 624.9,
            "range": "p90 +5.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1145.3,
            "range": "p90 +20.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 230,
            "range": "p90 +3.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 228,
            "range": "p90 +1.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 666.8,
            "range": "p90 +9.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 56.3,
            "range": "p90 +1.8",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "2e5d71c4df2f8547b37e602ff5e9bc1d13ee41ab",
          "message": "feat(client): show dotfiles as hidden on Windows (#424)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T05:55:01Z",
          "tree_id": "87b593db0ae59cde4ffc7efb043e1e07ccc2c3f6",
          "url": "https://github.com/andrewheberle/flarefs/commit/2e5d71c4df2f8547b37e602ff5e9bc1d13ee41ab"
        },
        "date": 1797400504000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 496.1,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 222,
            "range": "p90 +1.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 111.2,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.9,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 219.3,
            "range": "p90 +2.2",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 56.1,
            "range": "p90 +0.2",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 109,
            "range": "p90 +0.6",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.3",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1030.9,
            "range": "p90 +3.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 610,
            "range": "p90 +1.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 56.5,
            "range": "p90 +0.5",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 667,
            "range": "p90 +14.7",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 56,
            "range": "p90 +1.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 609.3,
            "range": "p90 +12.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 238.5,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 347.4,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 612.7,
            "range": "p90 +3.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1121.7,
            "range": "p90 +7.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 224.7,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 225.4,
            "range": "p90 +0.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 659.6,
            "range": "p90 +0.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 55.5,
            "range": "p90 +0.4",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "6f69748054fcdc37a0ac1a3ec43294c533a8427e",
          "message": "ci: save a core dump when stress-ng crashes (#425)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T06:37:48Z",
          "tree_id": "f1eef79f829d9af4a08a13c550db81e185a7a3e0",
          "url": "https://github.com/andrewheberle/flarefs/commit/6f69748054fcdc37a0ac1a3ec43294c533a8427e"
        },
        "date": 1797403072000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 495.4,
            "range": "p90 +1.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 221.8,
            "range": "p90 +1.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 111.5,
            "range": "p90 +0.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.8,
            "range": "p90 +0.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 219,
            "range": "p90 +1.7",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 56,
            "range": "p90 +0.6",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.5,
            "range": "p90 +0.8",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1025.9,
            "range": "p90 +0.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 607.4,
            "range": "p90 +2.5",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 56.7,
            "range": "p90 +0.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 668.2,
            "range": "p90 +0.5",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 57.5,
            "range": "p90 +0.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 608.6,
            "range": "p90 +3.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 238.8,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 348.6,
            "range": "p90 +6.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 610.7,
            "range": "p90 +2.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1118.6,
            "range": "p90 +24.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 223.6,
            "range": "p90 +23.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 222.7,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 659,
            "range": "p90 +16.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 55.3,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "1dfd1c22add721526cb1c3c379e376fb6aa8085c",
          "message": "test(client): run stress-ng's fstat and fpunch against a mount (#426)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T07:11:16Z",
          "tree_id": "faf0e94c5a5900557795cbcf8a81864ef18ece2f",
          "url": "https://github.com/andrewheberle/flarefs/commit/1dfd1c22add721526cb1c3c379e376fb6aa8085c"
        },
        "date": 1797405080000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 497.6,
            "range": "p90 +27.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 222.7,
            "range": "p90 +1.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 112.7,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.9,
            "range": "p90 +10.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 220.1,
            "range": "p90 +2.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 56.5,
            "range": "p90 +3.0",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.7,
            "range": "p90 +0.5",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1033.7,
            "range": "p90 +2.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 610.3,
            "range": "p90 +3.6",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 56.9,
            "range": "p90 +2.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 675.9,
            "range": "p90 +23.7",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 57,
            "range": "p90 +1.5",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 611,
            "range": "p90 +2.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 239.2,
            "range": "p90 +2.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 350.3,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 622.2,
            "range": "p90 +2.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1133.7,
            "range": "p90 +21.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 226.8,
            "range": "p90 +6.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 227.4,
            "range": "p90 +0.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 663.8,
            "range": "p90 +11.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 56.5,
            "range": "p90 +1.3",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "59a9473b7d3d066034e30c693d09edcbc453159c",
          "message": "fix(client): keep a file usable on Linux after it's unlinked while open (#427)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T09:17:21Z",
          "tree_id": "f0b71ea1de44334ed8f1964a675d670432f4adb7",
          "url": "https://github.com/andrewheberle/flarefs/commit/59a9473b7d3d066034e30c693d09edcbc453159c"
        },
        "date": 1797412645000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 500,
            "range": "p90 +23.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 226.7,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 114.1,
            "range": "p90 +1.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.6,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 223.7,
            "range": "p90 +3.2",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 57.7,
            "range": "p90 +1.7",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 110,
            "range": "p90 +16.6",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.5",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1042.4,
            "range": "p90 +2.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 614.7,
            "range": "p90 +1.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 59.6,
            "range": "p90 +0.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 683.3,
            "range": "p90 +8.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 58.6,
            "range": "p90 +0.6",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 616.8,
            "range": "p90 +6.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 240.8,
            "range": "p90 +1.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 351.7,
            "range": "p90 +4.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 626.1,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1153,
            "range": "p90 +2.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 232.5,
            "range": "p90 +2.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 230.3,
            "range": "p90 +2.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 674.9,
            "range": "p90 +0.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 56.8,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "982f7e4bf8233549f778f580e3ce5fe4b9a3ad82",
          "message": "test(server): budget what a large file's Commit costs (#430)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T10:44:34Z",
          "tree_id": "267801b41ce33f9ecc97712eb3d8799a3504a914",
          "url": "https://github.com/andrewheberle/flarefs/commit/982f7e4bf8233549f778f580e3ce5fe4b9a3ad82"
        },
        "date": 1797417878000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 496.7,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 222.6,
            "range": "p90 +14.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 111.9,
            "range": "p90 +1.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.8,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 221.3,
            "range": "p90 +1.9",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 56.3,
            "range": "p90 +0.8",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.7,
            "range": "p90 +1.3",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1026.5,
            "range": "p90 +0.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 610.8,
            "range": "p90 +1.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 57.4,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 669.8,
            "range": "p90 +0.8",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 56.3,
            "range": "p90 +0.8",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 609.3,
            "range": "p90 +3.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 238.6,
            "range": "p90 +1.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 349.1,
            "range": "p90 +8.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 613.5,
            "range": "p90 +1.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1122.4,
            "range": "p90 +16.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 224.6,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 225.6,
            "range": "p90 +0.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 659.7,
            "range": "p90 +1.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 55.5,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "28958e0ee19afed1320686ccfed06d9245981026",
          "message": "ci: stop the chown stressor and the scenario suite failing on timing (#431)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T11:14:23Z",
          "tree_id": "0806a42dc8c0b685858f9e503884def51f3a6138",
          "url": "https://github.com/andrewheberle/flarefs/commit/28958e0ee19afed1320686ccfed06d9245981026"
        },
        "date": 1797419667000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 496.2,
            "range": "p90 +22.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 222,
            "range": "p90 +2.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 112.3,
            "range": "p90 +44.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.9,
            "range": "p90 +3.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 221.1,
            "range": "p90 +2.9",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 56.1,
            "range": "p90 +1.0",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.8,
            "range": "p90 +0.4",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1023.3,
            "range": "p90 +0.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 610.6,
            "range": "p90 +0.7",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 57.1,
            "range": "p90 +0.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 668.1,
            "range": "p90 +14.6",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 56.9,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 610.5,
            "range": "p90 +20.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 239.3,
            "range": "p90 +1.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 347.7,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 612,
            "range": "p90 +5.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1118.1,
            "range": "p90 +22.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 222.4,
            "range": "p90 +7.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 223.9,
            "range": "p90 +2.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 659.4,
            "range": "p90 +178.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 55.8,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "773bebd944f8240f45da811316f5b53b0d093ee0",
          "message": "chore(deps): update dependency @cloudflare/vitest-plugin to v1.12.0 (#428)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-16T11:52:56Z",
          "tree_id": "26526d613f3e8a1b0814e07e1cdd16eab4f551a2",
          "url": "https://github.com/andrewheberle/flarefs/commit/773bebd944f8240f45da811316f5b53b0d093ee0"
        },
        "date": 1797421980000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 495.9,
            "range": "p90 +2.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 220.2,
            "range": "p90 +3.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 110.7,
            "range": "p90 +2.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.3,
            "range": "p90 +1.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 220.1,
            "range": "p90 +1.2",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 55.2,
            "range": "p90 +1.0",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.5,
            "range": "p90 +0.3",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.4",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1030.5,
            "range": "p90 +2.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 606.8,
            "range": "p90 +1.7",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 57.5,
            "range": "p90 +0.7",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 666.7,
            "range": "p90 +1.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 56.6,
            "range": "p90 +1.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 608.9,
            "range": "p90 +1.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 238.8,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 349.4,
            "range": "p90 +1.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 612.9,
            "range": "p90 +1.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1120.4,
            "range": "p90 +10.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 223.9,
            "range": "p90 +5.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 225.6,
            "range": "p90 +0.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 660.6,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 56,
            "range": "p90 +1.4",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "7781a2543126c4bfb97645ec26c4bb4660ca6c34",
          "message": "chore: enhance README with additional badges (#432)",
          "timestamp": "2026-12-16T12:05:10Z",
          "tree_id": "1e846233a79c80deee7168e6157d8e3433d6be09",
          "url": "https://github.com/andrewheberle/flarefs/commit/7781a2543126c4bfb97645ec26c4bb4660ca6c34"
        },
        "date": 1797422713000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 495.7,
            "range": "p90 +13.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 219,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 109.4,
            "range": "p90 +1.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.3,
            "range": "p90 +1.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 219,
            "range": "p90 +0.7",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 55.5,
            "range": "p90 +0.6",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.1,
            "range": "p90 +1.3",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1029.2,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 611,
            "range": "p90 +23.7",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 55.6,
            "range": "p90 +1.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 667.9,
            "range": "p90 +0.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 55.8,
            "range": "p90 +0.6",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 608.2,
            "range": "p90 +15.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 238.7,
            "range": "p90 +1.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 347.9,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 613.3,
            "range": "p90 +4.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1119.6,
            "range": "p90 +23.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 223.6,
            "range": "p90 +3.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 224.8,
            "range": "p90 +1.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 660,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 55.4,
            "range": "p90 +0.4",
            "extra": "9 runs, warm cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "55f1b0fc75902bb961a03c0f0719af6facc70d69",
          "message": "chore(deps): update dependency wrangler to v4.174.0 (#429)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-16T12:05:33Z",
          "tree_id": "e124d8f3c0f125728fb05a89584416e360cd4b15",
          "url": "https://github.com/andrewheberle/flarefs/commit/55f1b0fc75902bb961a03c0f0719af6facc70d69"
        },
        "date": 1797422737000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 495.7,
            "range": "p90 +25.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 219.9,
            "range": "p90 +3.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 111.4,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.3,
            "range": "p90 +1.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 220.3,
            "range": "p90 +1.5",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 56.3,
            "range": "p90 +0.0",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.5,
            "range": "p90 +0.6",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1025.7,
            "range": "p90 +1.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 606.7,
            "range": "p90 +4.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 57.3,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 665,
            "range": "p90 +2.6",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 57.1,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 607.9,
            "range": "p90 +18.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 239.1,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 347.7,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 611.6,
            "range": "p90 +2.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1119.7,
            "range": "p90 +19.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 224,
            "range": "p90 +3.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 291.4,
            "range": "p90 +6.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 657.4,
            "range": "p90 +1.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 55.1,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "35becb5fd1540c2afc48724d9e1dc8ed9178a76b",
          "message": "docs: warn that writing a database from two machines can lose data (#437)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T14:15:48Z",
          "tree_id": "16d1cc654a6c8be79778d3701a1e94ab8e373503",
          "url": "https://github.com/andrewheberle/flarefs/commit/35becb5fd1540c2afc48724d9e1dc8ed9178a76b"
        },
        "date": 1797430552000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 496.8,
            "range": "p90 +28.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 223.4,
            "range": "p90 +4.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 111.7,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.9,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 220.3,
            "range": "p90 +1.2",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 56,
            "range": "p90 +0.7",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.7,
            "range": "p90 +0.7",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1022.4,
            "range": "p90 +10.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 608.8,
            "range": "p90 +9.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 57.8,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 666.1,
            "range": "p90 +13.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 57.6,
            "range": "p90 +0.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 610,
            "range": "p90 +2.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 239,
            "range": "p90 +1.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 349.6,
            "range": "p90 +1.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 612.8,
            "range": "p90 +18.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1124.6,
            "range": "p90 +99.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 223.2,
            "range": "p90 +1.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 224.9,
            "range": "p90 +1.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 658.6,
            "range": "p90 +1.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 55.8,
            "range": "p90 +0.4",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "009d5c3f2c644182127f8673b5a2214e51085894",
          "message": "feat(server): take service keys with the mcp scope at /mcp (#438)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T02:45:33Z",
          "tree_id": "8af2d7c72ae3949592a538b2e98f18ee5038d7c5",
          "url": "https://github.com/andrewheberle/flarefs/commit/009d5c3f2c644182127f8673b5a2214e51085894"
        },
        "date": 1797475537000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 495.8,
            "range": "p90 +1.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 221.1,
            "range": "p90 +1.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 111.1,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.3,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 218.5,
            "range": "p90 +1.9",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 56.1,
            "range": "p90 +1.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.2,
            "range": "p90 +0.9",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.3",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1022.8,
            "range": "p90 +0.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 607.1,
            "range": "p90 +1.8",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 56.4,
            "range": "p90 +1.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 666.2,
            "range": "p90 +3.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 56.2,
            "range": "p90 +0.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 609.4,
            "range": "p90 +1.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 239,
            "range": "p90 +1.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 349.1,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 612.6,
            "range": "p90 +2.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1123,
            "range": "p90 +16.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 224.2,
            "range": "p90 +2.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 224.2,
            "range": "p90 +0.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 659.9,
            "range": "p90 +9.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 55.7,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "f55ec31b0279f4874c5c11f710ccac516e05fe09",
          "message": "fix(client): fail an open file whose content another machine changed (#441)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T04:16:56Z",
          "tree_id": "d742a7bac397da648ddb3c016c3aeb89fdd63ab6",
          "url": "https://github.com/andrewheberle/flarefs/commit/f55ec31b0279f4874c5c11f710ccac516e05fe09"
        },
        "date": 1797481020000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 496.1,
            "range": "p90 +25.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 220.5,
            "range": "p90 +4.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 110.8,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.7,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 219.6,
            "range": "p90 +0.8",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 55.8,
            "range": "p90 +0.5",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.5,
            "range": "p90 +0.8",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.5",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1028.9,
            "range": "p90 +2.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 609.5,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 56.9,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 668,
            "range": "p90 +1.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 57.5,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 608.1,
            "range": "p90 +6.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 239.2,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 347.9,
            "range": "p90 +1.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 614.3,
            "range": "p90 +5.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1116.1,
            "range": "p90 +250.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 223.6,
            "range": "p90 +80.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 223.4,
            "range": "p90 +2.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 659.3,
            "range": "p90 +0.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 55.7,
            "range": "p90 +0.1",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "21ab407d855a3383e4b8dc8658097028033196c5",
          "message": "fix(server)!: let only one Session at a time have a file open for writing (#442)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T06:01:40Z",
          "tree_id": "81a1bb1d1a6c5693e2d9a5458d5cab202f955da2",
          "url": "https://github.com/andrewheberle/flarefs/commit/21ab407d855a3383e4b8dc8658097028033196c5"
        },
        "date": 1797487304000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 496.1,
            "range": "p90 +1.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 223.1,
            "range": "p90 +0.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 111.8,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.6,
            "range": "p90 +0.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 221.6,
            "range": "p90 +0.3",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 56.7,
            "range": "p90 +1.5",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.4,
            "range": "p90 +1.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1025.2,
            "range": "p90 +0.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 610,
            "range": "p90 +0.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 57.1,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 669.7,
            "range": "p90 +27.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 56.2,
            "range": "p90 +1.6",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 607.5,
            "range": "p90 +18.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 238.7,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 347.7,
            "range": "p90 +2.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 610.6,
            "range": "p90 +5.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1119.7,
            "range": "p90 +22.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 222.4,
            "range": "p90 +2.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 226,
            "range": "p90 +0.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 657.1,
            "range": "p90 +2.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 109.3,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "3b60b94f622b8e17248d53871a3633e5da1d014e",
          "message": "docs: record ADR 0044, a tray app that shows each mount and signs the user back in (#452)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T07:28:10Z",
          "tree_id": "09ac04ee6ed7cbfcd1f9394e21f556c1dd2f36ff",
          "url": "https://github.com/andrewheberle/flarefs/commit/3b60b94f622b8e17248d53871a3633e5da1d014e"
        },
        "date": 1797492493000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 495.5,
            "range": "p90 +15.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 219.2,
            "range": "p90 +2.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 109.8,
            "range": "p90 +1.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 219.1,
            "range": "p90 +1.9",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 55.4,
            "range": "p90 +0.6",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.3,
            "range": "p90 +0.5",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1029.3,
            "range": "p90 +7.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 608.2,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 56.5,
            "range": "p90 +0.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 667.3,
            "range": "p90 +2.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 56.9,
            "range": "p90 +0.6",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 607.8,
            "range": "p90 +18.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 239.2,
            "range": "p90 +1.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 347.3,
            "range": "p90 +1.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 612.8,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1118.3,
            "range": "p90 +13.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 223.2,
            "range": "p90 +2.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 225.3,
            "range": "p90 +25.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 660.3,
            "range": "p90 +1.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 108.9,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "248c8bb82e52c22e9c880d314ed563509a91278b",
          "message": "feat(server): renew a Session's sign-in over its WebSocket (#443)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T07:43:51Z",
          "tree_id": "879d075cb590e54d1bbd27c47ac6deb16bae31ee",
          "url": "https://github.com/andrewheberle/flarefs/commit/248c8bb82e52c22e9c880d314ed563509a91278b"
        },
        "date": 1797493435000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 495.9,
            "range": "p90 +18.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 220.7,
            "range": "p90 +2.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 111.3,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.8,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 219.4,
            "range": "p90 +1.5",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 55.7,
            "range": "p90 +0.6",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.6,
            "range": "p90 +0.5",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.3",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1032.4,
            "range": "p90 +5.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 612.8,
            "range": "p90 +18.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 56.3,
            "range": "p90 +0.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 667.8,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 55.6,
            "range": "p90 +0.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 607.9,
            "range": "p90 +20.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 239,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 347.8,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 612.8,
            "range": "p90 +4.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1120.6,
            "range": "p90 +19.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 223.7,
            "range": "p90 +2.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 226.8,
            "range": "p90 +4.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 659.2,
            "range": "p90 +0.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 109.4,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "86420a7797e89f82bb36073ba5353fcaf597140b",
          "message": "fix(client): fail a flush waiting on a Commit that went to a Conflicted copy (#455)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T09:10:55Z",
          "tree_id": "307cb773dc5459fc49bdc50cd8fd86be746393c9",
          "url": "https://github.com/andrewheberle/flarefs/commit/86420a7797e89f82bb36073ba5353fcaf597140b"
        },
        "date": 1797498659000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 499.7,
            "range": "p90 +12.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 224.6,
            "range": "p90 +2.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 112.9,
            "range": "p90 +1.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.4,
            "range": "p90 +1.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 221.1,
            "range": "p90 +3.4",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 57.6,
            "range": "p90 +2.4",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 110,
            "range": "p90 +0.7",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.5",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1031.3,
            "range": "p90 +190.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 612.7,
            "range": "p90 +2.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 59,
            "range": "p90 +0.6",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 674.5,
            "range": "p90 +2.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 58.8,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 614.8,
            "range": "p90 +14.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 241.3,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 352.6,
            "range": "p90 +1.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 625,
            "range": "p90 +1.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1141.9,
            "range": "p90 +33.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 231,
            "range": "p90 +2.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 228.8,
            "range": "p90 +120.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 663.6,
            "range": "p90 +126.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 111.2,
            "range": "p90 +1.7",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "4f6088fc5fc79b74868b01d2f5a86fb54675db46",
          "message": "feat(client): renew a Session's sign-in in place (#454)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T09:37:59Z",
          "tree_id": "f3bfac4bf50c57b2f45009d9bdf3b6a196b44d9d",
          "url": "https://github.com/andrewheberle/flarefs/commit/4f6088fc5fc79b74868b01d2f5a86fb54675db46"
        },
        "date": 1797500283000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 498.1,
            "range": "p90 +13.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 222.9,
            "range": "p90 +21.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 112.7,
            "range": "p90 +3.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.9,
            "range": "p90 +0.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 219,
            "range": "p90 +1.3",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 56.7,
            "range": "p90 +0.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.8,
            "range": "p90 +0.7",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1032.9,
            "range": "p90 +6.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 610.9,
            "range": "p90 +2.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 57.2,
            "range": "p90 +1.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 673.1,
            "range": "p90 +0.7",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 57.4,
            "range": "p90 +0.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 611.1,
            "range": "p90 +1.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 239.5,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 349.4,
            "range": "p90 +2.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 617.5,
            "range": "p90 +3.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1129.1,
            "range": "p90 +25.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 227.1,
            "range": "p90 +4.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 225.7,
            "range": "p90 +0.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 662.1,
            "range": "p90 +1.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 109.9,
            "range": "p90 +1.7",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "ebd447310dd7aa6853877afd9a02921f1c1a8e69",
          "message": "feat(web): renew a Session's sign-in through a Worker route (#456)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T10:42:01Z",
          "tree_id": "4a7a775b2523bbd41c70f169418afb6a4963b5b5",
          "url": "https://github.com/andrewheberle/flarefs/commit/ebd447310dd7aa6853877afd9a02921f1c1a8e69"
        },
        "date": 1797504126000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 496.4,
            "range": "p90 +12.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 222.5,
            "range": "p90 +1.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 111.2,
            "range": "p90 +1.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 55,
            "range": "p90 +0.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 220.5,
            "range": "p90 +0.4",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 55.9,
            "range": "p90 +0.9",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.9,
            "range": "p90 +1.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.4",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1028.4,
            "range": "p90 +0.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 609.8,
            "range": "p90 +1.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 56.5,
            "range": "p90 +1.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 667.2,
            "range": "p90 +2.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 57.3,
            "range": "p90 +0.6",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 611.3,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 239.2,
            "range": "p90 +1.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 350,
            "range": "p90 +2.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 612.8,
            "range": "p90 +4.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1117.3,
            "range": "p90 +13.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 222.9,
            "range": "p90 +6.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 229.3,
            "range": "p90 +50.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 661.6,
            "range": "p90 +1.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 109.9,
            "range": "p90 +1.4",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "737b08b4782226a47a5efa73e137eac94684666c",
          "message": "feat(server): keep a dropped Session's Handles for 90 s, and resume it on reconnect (#458)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T14:15:16Z",
          "tree_id": "667af49ba410c89f118347016579d19885d5b6d4",
          "url": "https://github.com/andrewheberle/flarefs/commit/737b08b4782226a47a5efa73e137eac94684666c"
        },
        "date": 1797516921000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 499.7,
            "range": "p90 +15.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 225.4,
            "range": "p90 +2.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 113.4,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 55.4,
            "range": "p90 +0.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 221.8,
            "range": "p90 +1.3",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 56.9,
            "range": "p90 +0.9",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 109.3,
            "range": "p90 +1.3",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.4",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1038.7,
            "range": "p90 +2.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 615.5,
            "range": "p90 +0.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 58.3,
            "range": "p90 +2.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 675.2,
            "range": "p90 +0.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 58,
            "range": "p90 +1.0",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 613.1,
            "range": "p90 +2.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 240.1,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 351.2,
            "range": "p90 +2.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 623.8,
            "range": "p90 +15.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1139.1,
            "range": "p90 +17.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 228.4,
            "range": "p90 +3.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 228.9,
            "range": "p90 +2.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 664.5,
            "range": "p90 +0.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 110.7,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "f92286b67a9912504e0e50a83d70f7c00c88b868",
          "message": "fix(client): rewinddir, long names and truncation times on Linux (#460)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T00:12:49Z",
          "tree_id": "dcca053e714b363d33d08bc3858ab874074120d1",
          "url": "https://github.com/andrewheberle/flarefs/commit/f92286b67a9912504e0e50a83d70f7c00c88b868"
        },
        "date": 1797552773000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 498.4,
            "range": "p90 +13.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 221.7,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 112,
            "range": "p90 +1.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 54.7,
            "range": "p90 +0.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 221,
            "range": "p90 +0.6",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 56.3,
            "range": "p90 +1.4",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 108.8,
            "range": "p90 +0.9",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1035.8,
            "range": "p90 +0.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 610,
            "range": "p90 +0.5",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 57.9,
            "range": "p90 +0.7",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 671,
            "range": "p90 +1.2",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 57.9,
            "range": "p90 +0.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 611.9,
            "range": "p90 +16.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 239.5,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 348.9,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 620.8,
            "range": "p90 +3.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1135.5,
            "range": "p90 +9.1",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 227.6,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 228.7,
            "range": "p90 +0.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 663.2,
            "range": "p90 +12.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 110.4,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "b907bc4ba3e94486efbe3825dabf42d3049de73d",
          "message": "fix: show a folder's new times after a name in it changes (#464)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T02:49:55Z",
          "tree_id": "0c71147a849fdf77544669d118d0970c8e0d634c",
          "url": "https://github.com/andrewheberle/flarefs/commit/b907bc4ba3e94486efbe3825dabf42d3049de73d"
        },
        "date": 1797562198000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 499.9,
            "range": "p90 +20.0",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 225.2,
            "range": "p90 +1.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 114,
            "range": "p90 +1.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 55,
            "range": "p90 +0.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 224.3,
            "range": "p90 +2.2",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 57.5,
            "range": "p90 +0.4",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 110.3,
            "range": "p90 +1.7",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1027,
            "range": "p90 +5.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 617.1,
            "range": "p90 +24.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 58,
            "range": "p90 +0.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 675.8,
            "range": "p90 +1.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 57.7,
            "range": "p90 +1.7",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 614.4,
            "range": "p90 +8.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 241.2,
            "range": "p90 +0.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 352.4,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 624.9,
            "range": "p90 +1.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1145.4,
            "range": "p90 +15.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 230.4,
            "range": "p90 +4.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 227.5,
            "range": "p90 +2.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 660.8,
            "range": "p90 +17.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 111,
            "range": "p90 +0.9",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "d03d48454dc4411cfce0847aa444dcaad7d701fe",
          "message": "test(client): record Renews in the order they were written (#467)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T03:49:14Z",
          "tree_id": "61510fc1e3bf131d3d00d59a85d71b013cd4e6ca",
          "url": "https://github.com/andrewheberle/flarefs/commit/d03d48454dc4411cfce0847aa444dcaad7d701fe"
        },
        "date": 1797565757000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 499.2,
            "range": "p90 +11.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 224.2,
            "range": "p90 +3.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 113,
            "range": "p90 +1.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 55.3,
            "range": "p90 +1.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 224.2,
            "range": "p90 +4.1",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 55.9,
            "range": "p90 +1.8",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 109,
            "range": "p90 +0.7",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1037.9,
            "range": "p90 +0.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 610.5,
            "range": "p90 +0.8",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 58.2,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 672.5,
            "range": "p90 +17.9",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 57.2,
            "range": "p90 +1.3",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 611.9,
            "range": "p90 +1.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 240.3,
            "range": "p90 +0.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 349.5,
            "range": "p90 +4.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 622.7,
            "range": "p90 +4.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1140.6,
            "range": "p90 +22.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 227.3,
            "range": "p90 +5.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 229,
            "range": "p90 +5.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 663.8,
            "range": "p90 +11.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 110.1,
            "range": "p90 +0.8",
            "extra": "9 runs, warm cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "339930010+shrew-releaser[bot]@users.noreply.github.com",
            "name": "shrew-releaser[bot]",
            "username": "shrew-releaser[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "52873fb61f24bf6b08b557089e801ae141768cb9",
          "message": "chore(release): v0.7.0 (#413)\n\nCo-authored-by: shrew-releaser[bot] <339930010+shrew-releaser[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-18T04:15:40Z",
          "tree_id": "f7c75f4adbcb2638734c96e7257619a6ed7eb078",
          "url": "https://github.com/andrewheberle/flarefs/commit/52873fb61f24bf6b08b557089e801ae141768cb9"
        },
        "date": 1797567343000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "unit": "ms",
            "value": 499.4,
            "range": "p90 +14.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "unit": "ms",
            "value": 224.6,
            "range": "p90 +1.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "unit": "ms",
            "value": 113.5,
            "range": "p90 +24.5",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "unit": "ms",
            "value": 55,
            "range": "p90 +1.3",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "unit": "ms",
            "value": 222.7,
            "range": "p90 +2.6",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "unit": "ms",
            "value": 56.7,
            "range": "p90 +0.7",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "unit": "ms",
            "value": 109.3,
            "range": "p90 +0.4",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.5",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "unit": "ms",
            "value": 1040.8,
            "range": "p90 +0.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "unit": "ms",
            "value": 612.5,
            "range": "p90 +1.5",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "unit": "ms",
            "value": 58.7,
            "range": "p90 +0.1",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "unit": "ms",
            "value": 674.1,
            "range": "p90 +14.4",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "unit": "ms",
            "value": 58.5,
            "range": "p90 +0.5",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "unit": "ms",
            "value": 613.8,
            "range": "p90 +4.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "unit": "ms",
            "value": 240.5,
            "range": "p90 +1.6",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "unit": "ms",
            "value": 350.3,
            "range": "p90 +1.7",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "unit": "ms",
            "value": 625.7,
            "range": "p90 +4.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "unit": "ms",
            "value": 1146.3,
            "range": "p90 +14.4",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "unit": "ms",
            "value": 231.4,
            "range": "p90 +2.2",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "unit": "ms",
            "value": 231.3,
            "range": "p90 +0.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "unit": "ms",
            "value": 663.5,
            "range": "p90 +15.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "unit": "ms",
            "value": 5,
            "range": "p90 +0.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "unit": "ms",
            "value": 111,
            "range": "p90 +0.6",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          },
          {
            "name": "sharing-violation/refused",
            "value": 109.3,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "1727695dfc715f3eeae7abcb992572f8a5b1c407",
          "message": "ci(client): chart headline scenario times for the README (#474)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T06:54:28Z",
          "tree_id": "c7817bba565b44a6fb9c9381dcefbfa984adb794",
          "url": "https://github.com/andrewheberle/flarefs/commit/1727695dfc715f3eeae7abcb992572f8a5b1c407"
        },
        "date": 1797578248998,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 495.7,
            "range": "p90 +16.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 220.5,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 109.9,
            "range": "p90 +1.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.6,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 219.4,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 55.8,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108.4,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1028.6,
            "range": "p90 +2.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 607.1,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 57.4,
            "range": "p90 +1.9",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 668.5,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 56.2,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 607.3,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 238.5,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 347.8,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 613,
            "range": "p90 +3.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1119.6,
            "range": "p90 +178.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 222.5,
            "range": "p90 +4.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 224.4,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 660.2,
            "range": "p90 +6.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 110.2,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "abc4ef519698665194b44ab915a11b354fa96923",
          "message": "ci(client): keep an action's history when its noisy mark changes (#476)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T08:29:42Z",
          "tree_id": "5123c5ef86d503217ad9561c8ee744b74f5eeffd",
          "url": "https://github.com/andrewheberle/flarefs/commit/abc4ef519698665194b44ab915a11b354fa96923"
        },
        "date": 1797583975599,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 496.4,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 223.4,
            "range": "p90 +3.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 112.2,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.8,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 221,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 56.6,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108.6,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1031.3,
            "range": "p90 +31.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 608,
            "range": "p90 +10.6",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 56.7,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 668.6,
            "range": "p90 +2.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 56.8,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 609.9,
            "range": "p90 +2.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 239.3,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 347.9,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 608.1,
            "range": "p90 +4.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1110.8,
            "range": "p90 +15.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 220.5,
            "range": "p90 +3.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 226.5,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 659.8,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 109.4,
            "range": "p90 +1.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "b1f7d08a01bf0541228a7c4a8f43cb6bd2e151e1",
          "message": "chore(deps): group the MCP SDK's packages in Renovate (#477)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T08:36:33Z",
          "tree_id": "9e40643ada137dd713a1ed951fb8dacbe7bc3aed",
          "url": "https://github.com/andrewheberle/flarefs/commit/b1f7d08a01bf0541228a7c4a8f43cb6bd2e151e1"
        },
        "date": 1797584432330,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 496.5,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 221.9,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 111.2,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.9,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 221.4,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 56.1,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108.8,
            "range": "p90 +0.3",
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
            "value": 1025.6,
            "range": "p90 +6.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 610.1,
            "range": "p90 +2.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 55.8,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 667,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 56.8,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 608.1,
            "range": "p90 +6.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 238.9,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 349.1,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 614.5,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1121.5,
            "range": "p90 +29.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 224.2,
            "range": "p90 +3.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 225.2,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 659.9,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 110.1,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          }
        ]
      },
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
          "id": "258078a6d27020a57758df9a2da21ef3003667bd",
          "message": "fix(client): refuse an open for writing without waiting to log who has the file open (#475)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T16:57:44+08:00",
          "tree_id": "93ae40709a830a58ad7325a7005ff13121004c3a",
          "url": "https://github.com/andrewheberle/flarefs/commit/258078a6d27020a57758df9a2da21ef3003667bd"
        },
        "date": 1797585645487,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 495.8,
            "range": "p90 +2.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 221.6,
            "range": "p90 +3.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 110.8,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.2,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 220.6,
            "range": "p90 +1.9",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 56.6,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 109,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1029.3,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 606.9,
            "range": "p90 +18.9",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 56.7,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 662.9,
            "range": "p90 +5.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 56.3,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 607.8,
            "range": "p90 +44.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 238.8,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 54.6,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 346.5,
            "range": "p90 +3.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 609.6,
            "range": "p90 +25.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1118.9,
            "range": "p90 +8.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 223.9,
            "range": "p90 +7.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 226.7,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 659,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "cdce6cc91e58a2c9174ae68b1a6749b24b725c04",
          "message": "perf(server): check only the chunks a Commit's base Generation lacks (#481)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T10:17:34Z",
          "tree_id": "759ce4f63debe12b8ba4181e8e11067da3d47503",
          "url": "https://github.com/andrewheberle/flarefs/commit/cdce6cc91e58a2c9174ae68b1a6749b24b725c04"
        },
        "date": 1797590599003,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 495.9,
            "range": "p90 +1803.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 220.7,
            "range": "p90 +3.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 110.2,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.5,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 220.4,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 56,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108.2,
            "range": "p90 +1.5",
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
            "value": 1031.1,
            "range": "p90 +53.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 609.7,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 57.2,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 668.4,
            "range": "p90 +19.5",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 57.2,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 608.1,
            "range": "p90 +3.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 238.8,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 55.7,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 348.8,
            "range": "p90 +34.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 614.9,
            "range": "p90 +2.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1121.7,
            "range": "p90 +17.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 225.1,
            "range": "p90 +3.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 225.7,
            "range": "p90 +2.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 660.6,
            "range": "p90 +0.6",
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
      },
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
          "id": "a029a2de154fb996300352f755eaed2f68a8100a",
          "message": "perf(server): share extent pages between Generations (#482)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T11:57:40Z",
          "tree_id": "e8fa40165e77e4ab7262bf992c2ac40a7308ca29",
          "url": "https://github.com/andrewheberle/flarefs/commit/a029a2de154fb996300352f755eaed2f68a8100a"
        },
        "date": 1797596439895,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 495.6,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 219,
            "range": "p90 +2.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 109.5,
            "range": "p90 +2.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.3,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 219,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 56.1,
            "range": "p90 +11.9",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108.7,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1028.9,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 608.1,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 56.5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 667.3,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 56.3,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 607.8,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 239.1,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 55.1,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 347.4,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 613.5,
            "range": "p90 +2.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1115.2,
            "range": "p90 +14.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 223,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 225.2,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 661.5,
            "range": "p90 +0.1",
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
      },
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
          "id": "3c1e81a475d4bb93c2979071ff1876b45019494b",
          "message": "perf(server): move stored extent lists to shared pages (#485)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T13:01:25Z",
          "tree_id": "20c1112d797c81fee273cb969066c8c849915dbf",
          "url": "https://github.com/andrewheberle/flarefs/commit/3c1e81a475d4bb93c2979071ff1876b45019494b"
        },
        "date": 1797600292823,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 498.4,
            "range": "p90 +20.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 223,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 113.5,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.8,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 221.9,
            "range": "p90 +2.0",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 57.5,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 109.9,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1028.5,
            "range": "p90 +6.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 613.3,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 58.9,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 674.6,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 58.5,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 615.3,
            "range": "p90 +21.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 240.8,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 56.7,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 352.1,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 624.3,
            "range": "p90 +8.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1141.2,
            "range": "p90 +9.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 228.9,
            "range": "p90 +3.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 233.4,
            "range": "p90 +28.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 662.3,
            "range": "p90 +0.1",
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
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "35e0643b136ed22f73c826cb72c5345e40096d0a",
          "message": "fix(deps): update module github.com/coder/websocket to v1.8.17 (#483)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-18T22:03:53+08:00",
          "tree_id": "cd28a8c588d203323c7522c67fb185b00baf3d52",
          "url": "https://github.com/andrewheberle/flarefs/commit/35e0643b136ed22f73c826cb72c5345e40096d0a"
        },
        "date": 1797605314497,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 495.9,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 221.5,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 111.6,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.4,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 222.1,
            "range": "p90 +4.5",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 56.1,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108.6,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1032,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 611.3,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 56.3,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 668.8,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 57.1,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 609.7,
            "range": "p90 +19.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 238.8,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 55.3,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 348.2,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 614.8,
            "range": "p90 +4.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1123.4,
            "range": "p90 +11.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 223.5,
            "range": "p90 +2.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 224.9,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 659.9,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "e655d22764a9b37712b6904ab478916c46f3e05a",
          "message": "fix(deps): update mcp typescript sdk to v2.6.0 (#479)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-18T22:04:13+08:00",
          "tree_id": "cdfabcec296fc2df71c2a4cf50d0d41a8919694c",
          "url": "https://github.com/andrewheberle/flarefs/commit/e655d22764a9b37712b6904ab478916c46f3e05a"
        },
        "date": 1797605947526,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 499.5,
            "range": "p90 +33.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 227,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 113.7,
            "range": "p90 +11.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.8,
            "range": "p90 +2.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 223,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 57,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108.7,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1035.5,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 613.3,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 58.2,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 672.6,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 58,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 613,
            "range": "p90 +15.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 240.2,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 56.2,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 350.8,
            "range": "p90 +7.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 622.5,
            "range": "p90 +4.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1137.5,
            "range": "p90 +21.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 229.7,
            "range": "p90 +9.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 229.4,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 677.1,
            "range": "p90 +3.2",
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
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "1e1253841e6221b00187e0647d16b68afb68db12",
          "message": "chore(deps): update dependency @playwright/test to v1.66.1 (#465)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-18T22:04:33+08:00",
          "tree_id": "062574b62118e9728a74d1284760bad684d7edfa",
          "url": "https://github.com/andrewheberle/flarefs/commit/1e1253841e6221b00187e0647d16b68afb68db12"
        },
        "date": 1797606147015,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 499.2,
            "range": "p90 +24.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 224,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 112.6,
            "range": "p90 +2.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.8,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 222.6,
            "range": "p90 +2.6",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 56.3,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 109,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1035.8,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 612.2,
            "range": "p90 +2.9",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 57.9,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 672.8,
            "range": "p90 +1.9",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 56.3,
            "range": "p90 +2.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 614,
            "range": "p90 +4.2",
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
            "name": "sharing-violation/refused",
            "value": 56,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 349.9,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 622.2,
            "range": "p90 +17.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1133.8,
            "range": "p90 +11.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 227.6,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 226.1,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 664,
            "range": "p90 +16.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "242d73e10c5e8429ef3469bec9718e360d21cd9b",
          "message": "feat(server): accept Commits that send only the extents that changed (#487)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T14:28:18Z",
          "tree_id": "4cdd34f6f379e47bccc8b843c5905889e3e0bf46",
          "url": "https://github.com/andrewheberle/flarefs/commit/242d73e10c5e8429ef3469bec9718e360d21cd9b"
        },
        "date": 1797607278760,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 497.1,
            "range": "p90 +18.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 222.2,
            "range": "p90 +1.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 112,
            "range": "p90 +1.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.7,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 220.8,
            "range": "p90 +2.2",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 56.6,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108.6,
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
            "value": 1035,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 610.8,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 58.7,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 676.3,
            "range": "p90 +15.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 56.9,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 611.3,
            "range": "p90 +9.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 239.1,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 56,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 350.2,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 620.1,
            "range": "p90 +4.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1134.4,
            "range": "p90 +24.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 228.1,
            "range": "p90 +18.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 227.3,
            "range": "p90 +23.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 662.6,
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
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "5f946ef84dc7651f94cebfb1ba97e2aa28e51bb0",
          "message": "fix(deps): update dependency @cloudflare/workers-oauth-provider to v1.5.0 (#463)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-18T23:10:39+08:00",
          "tree_id": "987509860acac9c7ab7dd838ceb22e7b3d859665",
          "url": "https://github.com/andrewheberle/flarefs/commit/5f946ef84dc7651f94cebfb1ba97e2aa28e51bb0"
        },
        "date": 1797608350766,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 499.7,
            "range": "p90 +14.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 224.8,
            "range": "p90 +12.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 112.9,
            "range": "p90 +2.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.4,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 223.1,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 57,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 109.7,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1037.8,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 614.6,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 58.7,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 674.5,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 58.4,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 613.2,
            "range": "p90 +8.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 240.3,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 56.5,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 349.9,
            "range": "p90 +3.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 625.2,
            "range": "p90 +8.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1146.2,
            "range": "p90 +34.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 229.6,
            "range": "p90 +3.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 232,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 681.2,
            "range": "p90 +6.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "574a8a72c96007859107c841e2353e6da696c9e7",
          "message": "chore(deps): update dependency @cloudflare/vitest-plugin to v1.13.0 (#439)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-18T23:14:30+08:00",
          "tree_id": "15e2e5773f48635d572d925e6262efab4c12d4bb",
          "url": "https://github.com/andrewheberle/flarefs/commit/574a8a72c96007859107c841e2353e6da696c9e7"
        },
        "date": 1797608927209,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 498,
            "range": "p90 +16.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 223.9,
            "range": "p90 +4.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 113.8,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.6,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 223.5,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 56.8,
            "range": "p90 +2.0",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 109.2,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1041.1,
            "range": "p90 +3.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 611.8,
            "range": "p90 +4.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 57.2,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 678,
            "range": "p90 +14.5",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 58.3,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 613,
            "range": "p90 +2.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 240.2,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 56.8,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 350.8,
            "range": "p90 +2.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 623.1,
            "range": "p90 +2.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1138.8,
            "range": "p90 +7.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 229.6,
            "range": "p90 +14.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 228.7,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 665,
            "range": "p90 +9.9",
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
      },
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
          "id": "2d8362ff4b6259c354a44b036d20adbc6ece5e58",
          "message": "perf(client): send only the extents that changed in a Commit (#489)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T15:55:31Z",
          "tree_id": "4f08b2b1e4b32d112841f266d46efd62d8a0a383",
          "url": "https://github.com/andrewheberle/flarefs/commit/2d8362ff4b6259c354a44b036d20adbc6ece5e58"
        },
        "date": 1797610815273,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 495.8,
            "range": "p90 +28.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 223.3,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 112.8,
            "range": "p90 +5.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.9,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 220.6,
            "range": "p90 +4.6",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 56.9,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108.8,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1028.2,
            "range": "p90 +7.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 612.7,
            "range": "p90 +4.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 56.8,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 669.6,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 57.6,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 609.4,
            "range": "p90 +13.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 239.3,
            "range": "p90 +2.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 55.8,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 350,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 613.2,
            "range": "p90 +8.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1125.2,
            "range": "p90 +35.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 226.1,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 223.2,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 658.8,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "7a4434bd9a1ba04a6f0cf44c7a4229ac9af84f70",
          "message": "perf: read only what changed in a file's extents since the client's copy (#490)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T01:12:09Z",
          "tree_id": "b6ae7ff44bd519eadeb3929cbfaa060a6f7f1f93",
          "url": "https://github.com/andrewheberle/flarefs/commit/7a4434bd9a1ba04a6f0cf44c7a4229ac9af84f70"
        },
        "date": 1797644176206,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 495.6,
            "range": "p90 +12.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 220.8,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 110.3,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.7,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 218.9,
            "range": "p90 +2.6",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 55.9,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108.4,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1028.2,
            "range": "p90 +2.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 608.2,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 56.7,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 664,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 56.5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 609.2,
            "range": "p90 +23.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 239.6,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 55.4,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 348.1,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 613.7,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1119.1,
            "range": "p90 +12.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 223.8,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 226,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 658.7,
            "range": "p90 +1.0",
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
      },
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
          "id": "392b27a7c94155a03922f6ce4b1cea12cf704ec0",
          "message": "feat: give a Volume an Incarnation, and react in the client when a Rollback changes it (#493)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T04:01:46Z",
          "tree_id": "8c928901849de66cef2ede02c3544c3304cb1768",
          "url": "https://github.com/andrewheberle/flarefs/commit/392b27a7c94155a03922f6ce4b1cea12cf704ec0"
        },
        "date": 1797654371700,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 500.4,
            "range": "p90 +12.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 225.2,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 113.5,
            "range": "p90 +22.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 55.8,
            "range": "p90 +11.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 222.8,
            "range": "p90 +3.3",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 57.5,
            "range": "p90 +2.1",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 110.3,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1039.9,
            "range": "p90 +63.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 614.7,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 59.1,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 679.5,
            "range": "p90 +12.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 58.7,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 613.3,
            "range": "p90 +2.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 241,
            "range": "p90 +1.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 57.4,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 352.2,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 622.6,
            "range": "p90 +2.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1143.9,
            "range": "p90 +3.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 230.6,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 232.2,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 663.6,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "fc3b3b2c081c0e0895e67458d02b3b90244381b3",
          "message": "feat(server): let the operator roll a Volume back to a moment in the last 30 days (#495)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T05:50:20Z",
          "tree_id": "039bb779cd3446b0322e1a5de915ccf44ed4c372",
          "url": "https://github.com/andrewheberle/flarefs/commit/fc3b3b2c081c0e0895e67458d02b3b90244381b3"
        },
        "date": 1797660848213,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 495.1,
            "range": "p90 +27.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 218.1,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 109.9,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.6,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 218.1,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 55.5,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108.2,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1022.9,
            "range": "p90 +22.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 606.4,
            "range": "p90 +17.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 56.4,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 661.8,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 56.5,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 605.3,
            "range": "p90 +13.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 238.6,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 54.8,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 346.5,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 608.1,
            "range": "p90 +5.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1107.1,
            "range": "p90 +28.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 221.4,
            "range": "p90 +3.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 221.4,
            "range": "p90 +93.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 656.3,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "0ade5c4ba7383e89fbcd123affaf44ec18f8bdba",
          "message": "feat(server): export a Volume, sealed, for Backups (#497)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T07:48:07Z",
          "tree_id": "42ec23ffadc46e09ae131b32292801083e582121",
          "url": "https://github.com/andrewheberle/flarefs/commit/0ade5c4ba7383e89fbcd123affaf44ec18f8bdba"
        },
        "date": 1797667946223,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 495.8,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 219.5,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 110.5,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.4,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 219.1,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 55,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1028.3,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 608.5,
            "range": "p90 +34.7",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 55.6,
            "range": "p90 +15.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 667.1,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 55.4,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 609,
            "range": "p90 +20.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 238.7,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 55.4,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 348.1,
            "range": "p90 +1.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 613.3,
            "range": "p90 +2.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1116.8,
            "range": "p90 +20.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 223.8,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 225.4,
            "range": "p90 +7.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 660.9,
            "range": "p90 +14.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "058b71e60d517407309203c05a2fc4461641f758",
          "message": "chore(deps): update debian:trixie docker digest to a6a49c7 (#494)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-19T16:16:59+08:00",
          "tree_id": "17dc5edee46017ed31f734738af1e288fd4c2fc3",
          "url": "https://github.com/andrewheberle/flarefs/commit/058b71e60d517407309203c05a2fc4461641f758"
        },
        "date": 1797669960917,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 497.7,
            "range": "p90 +15.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 221.9,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 111.9,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 55,
            "range": "p90 +11.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 220.6,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 56.7,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 109.1,
            "range": "p90 +0.4",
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
            "value": 1034.5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 611.3,
            "range": "p90 +2.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 58.1,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 670.2,
            "range": "p90 +3.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 57.7,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 610.5,
            "range": "p90 +19.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 239.6,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 56,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 349.4,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 620.7,
            "range": "p90 +10.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1133.2,
            "range": "p90 +18.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 226.3,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 226.6,
            "range": "p90 +280.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 663,
            "range": "p90 +0.2",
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
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "c20a882f291a6dfb291725c588c781df29349c5d",
          "message": "chore(deps): update actions/create-github-app-token action to v3.5.0 (#492)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-19T16:17:26+08:00",
          "tree_id": "91def05078617b68aeb5c9f8b8f3c48e5c2ccab2",
          "url": "https://github.com/andrewheberle/flarefs/commit/c20a882f291a6dfb291725c588c781df29349c5d"
        },
        "date": 1797669990044,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 495.6,
            "range": "p90 +13.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 219.7,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 110.4,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.2,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 218.3,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 55.9,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 107.9,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1029.6,
            "range": "p90 +22.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 605.8,
            "range": "p90 +2.5",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 56,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 663.1,
            "range": "p90 +3.8",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 55.4,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 607.5,
            "range": "p90 +5.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 238.6,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 55.7,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 347.3,
            "range": "p90 +1.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 613,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1117.1,
            "range": "p90 +12.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 223.4,
            "range": "p90 +3.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 225.1,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 660.1,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "5018104982655bfde9cdd3a81b93e1d7c4407474",
          "message": "chore(deps): update googleapis/release-please-action action to v5.0.4 (#491)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-19T16:17:58+08:00",
          "tree_id": "4bab545e9fc03a1980fda40427992182a1841a42",
          "url": "https://github.com/andrewheberle/flarefs/commit/5018104982655bfde9cdd3a81b93e1d7c4407474"
        },
        "date": 1797670168980,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 498.3,
            "range": "p90 +25.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 224.1,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 113.8,
            "range": "p90 +4.2",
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
            "value": 222.7,
            "range": "p90 +7.7",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 57.5,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 109.4,
            "range": "p90 +0.6",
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
            "value": 1038.7,
            "range": "p90 +4.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 610.6,
            "range": "p90 +3.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 58,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 672.8,
            "range": "p90 +12.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 57.3,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 614.1,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 240.4,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 56.3,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 349.9,
            "range": "p90 +3.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 623.1,
            "range": "p90 +3.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1141.3,
            "range": "p90 +6.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 229.6,
            "range": "p90 +5.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 227.6,
            "range": "p90 +2.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 664,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "89f63bdc65b20fd3a4491f56fab8499a83f0dd4e",
          "message": "feat(client): take Backups of a Volume into a local folder (#498)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T09:17:07Z",
          "tree_id": "ba3df52e072678c36319d435e1da3cd15577877b",
          "url": "https://github.com/andrewheberle/flarefs/commit/89f63bdc65b20fd3a4491f56fab8499a83f0dd4e"
        },
        "date": 1797673297731,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 496.4,
            "range": "p90 +21.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 222.3,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 111.1,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.8,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 220,
            "range": "p90 +2.6",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 55.9,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108.7,
            "range": "p90 +0.6",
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
            "value": 1031.1,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 610.4,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 56.9,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 668,
            "range": "p90 +2.8",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 55.2,
            "range": "p90 +3.5",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 609.5,
            "range": "p90 +1.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 239.5,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 56.2,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 349.1,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 615,
            "range": "p90 +2.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1126.5,
            "range": "p90 +15.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 225.7,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 226,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 662.7,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "4a7536a25251958ee4ef9c7506e3ba6679973d64",
          "message": "feat(client): schedule Backups with systemd units and a container image (#500)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T09:56:28Z",
          "tree_id": "0d24f788b364c35182aefda7053e2766621397e2",
          "url": "https://github.com/andrewheberle/flarefs/commit/4a7536a25251958ee4ef9c7506e3ba6679973d64"
        },
        "date": 1797675660239,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 497.8,
            "range": "p90 +25.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 224.4,
            "range": "p90 +3.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 112.9,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 55.1,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 221.8,
            "range": "p90 +2.5",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 56.8,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108.8,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1041.1,
            "range": "p90 +15.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 611.6,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 57.9,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 670,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 57.4,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 610,
            "range": "p90 +2.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 239.7,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 56.1,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 348.2,
            "range": "p90 +2.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 621.5,
            "range": "p90 +2.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1132.8,
            "range": "p90 +9.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 227.5,
            "range": "p90 +5.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 226.3,
            "range": "p90 +3.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 663.7,
            "range": "p90 +1.0",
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
      },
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
          "id": "bfa61c9631e4ceee04520b8fc8e1b551674a75a9",
          "message": "docs: settle restoring files from a Backup, and repairing lost chunks (#502)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T18:03:58+08:00",
          "tree_id": "68f1d5a15359f92c0c3dc4cfc9169304440720e6",
          "url": "https://github.com/andrewheberle/flarefs/commit/bfa61c9631e4ceee04520b8fc8e1b551674a75a9"
        },
        "date": 1797676087448,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 495.9,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 220.3,
            "range": "p90 +2.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 110.9,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.2,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 220.6,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 55.5,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 109,
            "range": "p90 +0.3",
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
            "value": 1030.1,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 606.4,
            "range": "p90 +2.8",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 57,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 665.4,
            "range": "p90 +2.6",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 56.7,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 609.3,
            "range": "p90 +7.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 238.5,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 55.5,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 349.1,
            "range": "p90 +3.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 613,
            "range": "p90 +3.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1121.2,
            "range": "p90 +16.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 224.8,
            "range": "p90 +19.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 227.7,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 660,
            "range": "p90 +2.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "2bac1addd38fe162dbfd2d619776309a234da4a0",
          "message": "feat(client): list the snapshots and files in a Backup (#503)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T11:05:38Z",
          "tree_id": "81ba609364b517bfeb447a9fb6dd885b05ba5ada",
          "url": "https://github.com/andrewheberle/flarefs/commit/2bac1addd38fe162dbfd2d619776309a234da4a0"
        },
        "date": 1797679779517,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 499.2,
            "range": "p90 +17.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 225.2,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 113.6,
            "range": "p90 +12.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 55.3,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 223.7,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 57.4,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 109.8,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1036.2,
            "range": "p90 +38.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 614.4,
            "range": "p90 +2.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 59.2,
            "range": "p90 +8.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 676.2,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 58.6,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 613.2,
            "range": "p90 +2.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 240.7,
            "range": "p90 +9.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 56.1,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 350.9,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 622.7,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1140.6,
            "range": "p90 +20.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 229.5,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 228,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 663.3,
            "range": "p90 +0.3",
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
      },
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
          "id": "71afd0a0cf7ccf29b344486b1ee50692b6b568a3",
          "message": "test(client): hold a chunk request from the server until its cost has nearly passed (#518)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T12:03:19Z",
          "tree_id": "1ba62589bb55c2a75cf522e353cc84edc42758f9",
          "url": "https://github.com/andrewheberle/flarefs/commit/71afd0a0cf7ccf29b344486b1ee50692b6b568a3"
        },
        "date": 1797683269710,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 500.6,
            "range": "p90 +26.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 220.1,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 110.6,
            "range": "p90 +15.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.7,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 219.2,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 56.3,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108.3,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1029.7,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 613.7,
            "range": "p90 +5.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 56.8,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 672.8,
            "range": "p90 +25.9",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 55.4,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 613.7,
            "range": "p90 +19.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 239.3,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 55.7,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 348.1,
            "range": "p90 +11.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 617.2,
            "range": "p90 +15.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1122.8,
            "range": "p90 +24.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 223.2,
            "range": "p90 +3.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 226.5,
            "range": "p90 +600.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 661.3,
            "range": "p90 +30.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "bef7f8505286fd835e99fcbf704d3100cfe2ae84",
          "message": "feat(client): restore files from a Backup to a local folder (#517)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T12:20:36Z",
          "tree_id": "ee723e5ee04326cd09dd767719162dc27f68bac6",
          "url": "https://github.com/andrewheberle/flarefs/commit/bef7f8505286fd835e99fcbf704d3100cfe2ae84"
        },
        "date": 1797684408926,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 512,
            "range": "p90 +22.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 229.5,
            "range": "p90 +6.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 117.6,
            "range": "p90 +13.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 55.1,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 221.2,
            "range": "p90 +3.7",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 57,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 109.8,
            "range": "p90 +0.4",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1041.6,
            "range": "p90 +71.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 620,
            "range": "p90 +24.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 59.1,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 683,
            "range": "p90 +21.9",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 58.2,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 622.3,
            "range": "p90 +16.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 240.1,
            "range": "p90 +14.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 56.5,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 350.7,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 630.5,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1149.7,
            "range": "p90 +30.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 230.6,
            "range": "p90 +5.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 229.3,
            "range": "p90 +2.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 660.5,
            "range": "p90 +21.4",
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
      },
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
          "id": "b0447658ff28227f6ade20fa170da25ed6f653b1",
          "message": "docs: settle Chunk passes for chunk requests (ADR 0046) (#522)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T20:30:10+08:00",
          "tree_id": "77d7e4aeb949564a597a7bb99aefef66af8b5cad",
          "url": "https://github.com/andrewheberle/flarefs/commit/b0447658ff28227f6ade20fa170da25ed6f653b1"
        },
        "date": 1797684951522,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 499.3,
            "range": "p90 +14.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 219.7,
            "range": "p90 +43.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 110.6,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.2,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 219.3,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 55.9,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108.2,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1032.5,
            "range": "p90 +52.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 611.5,
            "range": "p90 +2.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 56.9,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 671.5,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 56.2,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 612.7,
            "range": "p90 +25.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 238.5,
            "range": "p90 +3.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 55,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 346.9,
            "range": "p90 +2.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 616.3,
            "range": "p90 +4.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 1122.2,
            "range": "p90 +16.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 223.1,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 225.5,
            "range": "p90 +32.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 665.2,
            "range": "p90 +3.2",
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
      },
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
          "id": "98ae883759fad2c03da1ba342c40a177a2e09c87",
          "message": "test(client): recalibrate the common proxy profile's upload cost (#521)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T12:36:43Z",
          "tree_id": "10d365f88647bab27c51888fe00fd81821bf5b17",
          "url": "https://github.com/andrewheberle/flarefs/commit/98ae883759fad2c03da1ba342c40a177a2e09c87"
        },
        "date": 1797685227019,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 312.1,
            "range": "p90 +32.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 226,
            "range": "p90 +2.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 115.3,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 55.2,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 225.8,
            "range": "p90 +3.0",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 57.4,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 109.9,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1040.3,
            "range": "p90 +9.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 428.4,
            "range": "p90 +12.6",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 58.9,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 489.8,
            "range": "p90 +33.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 59.6,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 427.9,
            "range": "p90 +17.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 241.4,
            "range": "p90 +5.0",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 57,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 353.2,
            "range": "p90 +3.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 436,
            "range": "p90 +9.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 957.3,
            "range": "p90 +17.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 230.7,
            "range": "p90 +3.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 230.3,
            "range": "p90 +2.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 482,
            "range": "p90 +21.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "3e2140b51baa6c456d50359a94ff7b4dcd592768",
          "message": "chore(deps): update golangci/golangci-lint-action action to v10 (#520)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-19T21:20:01+08:00",
          "tree_id": "af31372cb09d639e8575e1d2b2d90723a1fd9695",
          "url": "https://github.com/andrewheberle/flarefs/commit/3e2140b51baa6c456d50359a94ff7b4dcd592768"
        },
        "date": 1797687867294,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 302.4,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 218.7,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 109.6,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.4,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 220,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 56,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108.3,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1030.1,
            "range": "p90 +106.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 411.9,
            "range": "p90 +3.7",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 57,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 472.7,
            "range": "p90 +11.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 56.9,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 414.1,
            "range": "p90 +17.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 239.2,
            "range": "p90 +7.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 55.6,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 347.3,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 418,
            "range": "p90 +10.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 925.4,
            "range": "p90 +18.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 222.5,
            "range": "p90 +2.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 226.6,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 462,
            "range": "p90 +2.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          }
        ]
      },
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
          "id": "96b2d371001b28cf5549aeeae35ac42d8243b9cf",
          "message": "feat(client): restore files from a Backup into the Volume (#523)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T22:31:21+08:00",
          "tree_id": "30695d386d6ab97842a325785052cfcd4b891610",
          "url": "https://github.com/andrewheberle/flarefs/commit/96b2d371001b28cf5549aeeae35ac42d8243b9cf"
        },
        "date": 1797691929248,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 306.3,
            "range": "p90 +16.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 221.2,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 111.7,
            "range": "p90 +68.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.8,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 222.2,
            "range": "p90 +1.7",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 56.9,
            "range": "p90 +4.4",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 108.3,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1049.4,
            "range": "p90 +56.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 421.3,
            "range": "p90 +21.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 57.4,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 481.8,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 57.9,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 420.5,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 239.7,
            "range": "p90 +17.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 55.4,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 349.5,
            "range": "p90 +13.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 429.5,
            "range": "p90 +26.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 944.7,
            "range": "p90 +6.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 227.2,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 228.1,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 481.4,
            "range": "p90 +1.1",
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
      },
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
          "id": "c582eb2fe80f754fce735d5606f8345d185a47e3",
          "message": "fix(server): answer a client's WebSocket close (#525)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T14:39:59Z",
          "tree_id": "aa6f1c958e104a5e349ea6bebb6afe36e29d7232",
          "url": "https://github.com/andrewheberle/flarefs/commit/c582eb2fe80f754fce735d5606f8345d185a47e3"
        },
        "date": 1797692252430,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 308.1,
            "range": "p90 +14.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 223.3,
            "range": "p90 +3.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 112.6,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 54.7,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 221.3,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 56.6,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 109.1,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "lookup-missing/again",
            "value": 5,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "10 runs, cold cache"
          },
          {
            "name": "read-scattered-cold/read",
            "value": 1036.6,
            "range": "p90 +16.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 419.7,
            "range": "p90 +6.5",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 57.8,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 483.4,
            "range": "p90 +21.8",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 58.8,
            "range": "p90 +0.0",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 422.3,
            "range": "p90 +25.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 239.4,
            "range": "p90 +10.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 55.7,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 349.9,
            "range": "p90 +2.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 430.8,
            "range": "p90 +7.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 944.2,
            "range": "p90 +12.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 228.7,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 228.5,
            "range": "p90 +3.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 478.6,
            "range": "p90 +7.8",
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
      },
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
          "id": "2601888364c436567729a3331df377eabce55fe6",
          "message": "feat(server): authorize chunk requests by a Chunk pass, without KV (#524)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T15:06:54Z",
          "tree_id": "3200cbe1db0f89d0bcb4b361e94ba8b66d58f95c",
          "url": "https://github.com/andrewheberle/flarefs/commit/2601888364c436567729a3331df377eabce55fe6"
        },
        "date": 1797693932754,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "create-rename-delete/create",
            "value": 308.9,
            "range": "p90 +9.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/rename",
            "value": 221.8,
            "range": "p90 +2.9",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/delete",
            "value": 111.7,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "create-rename-delete/gone",
            "value": 55.1,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "list-folder/list",
            "value": 221.1,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "list-folder/again",
            "value": 56.8,
            "range": "p90 +3.8",
            "unit": "ms",
            "extra": "5 runs, cold cache"
          },
          {
            "name": "lookup-missing/first",
            "value": 109.1,
            "range": "p90 +2.9",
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
            "value": 1047.9,
            "range": "p90 +295.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "save-in-large-folder/save",
            "value": 422.5,
            "range": "p90 +1.8",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look",
            "value": 59.3,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/office-save",
            "value": 479.7,
            "range": "p90 +3.2",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-in-large-folder/look-again",
            "value": 58.4,
            "range": "p90 +0.3",
            "unit": "ms",
            "extra": "2 runs, warm cache"
          },
          {
            "name": "save-seen/save",
            "value": 420.9,
            "range": "p90 +4.3",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "save-seen/reread",
            "value": 240.4,
            "range": "p90 +7.6",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/refused",
            "value": 55.9,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "sharing-violation/readonly",
            "value": 348.8,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/open",
            "value": 430.6,
            "range": "p90 +3.4",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/save",
            "value": 939.7,
            "range": "p90 +29.5",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "word-open-save-close/close",
            "value": 228,
            "range": "p90 +9.7",
            "unit": "ms",
            "extra": "9 runs, warm cache"
          },
          {
            "name": "write-large-file/fill",
            "value": 226,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-append",
            "value": 483.2,
            "range": "p90 +4.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/close",
            "value": 5,
            "range": "p90 +0.6",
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
          "id": "b237787cde0f79b195a373f50bd388bf0139725b",
          "message": "test(client): draw the integration proxy's delays with jitter (#397)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T03:04:14Z",
          "tree_id": "d3feadd641fe2d5ab251e51be90f4cb9ea43c911",
          "url": "https://github.com/andrewheberle/flarefs/commit/b237787cde0f79b195a373f50bd388bf0139725b"
        },
        "date": 1797303859000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5121.2,
            "range": "p90 +120.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1216.3,
            "range": "p90 +59.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 338.1,
            "range": "p90 +52.1",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 138.9,
            "range": "p90 +31.0",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "72304b12a9139e49e1c210574929d7c0e1711bf1",
          "message": "docs: describe FlareFS as a beta in the README's status (#398)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T03:09:19Z",
          "tree_id": "501138a303d4a4f471859238f61c69145ff5e25c",
          "url": "https://github.com/andrewheberle/flarefs/commit/72304b12a9139e49e1c210574929d7c0e1711bf1"
        },
        "date": 1797304162000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5040.7,
            "range": "p90 +41.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1207.9,
            "range": "p90 +23.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 225.4,
            "range": "p90 +1.2",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 92.9,
            "range": "p90 +0.1",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "753265d9557dab7104c9a2ced686fef24ad81eee",
          "message": "chore(deps): update dependency typescript-eslint to v8.76.0 (#392)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-15T04:00:13Z",
          "tree_id": "b8bdfcb3737d9c637715182d87024c3b2e5ae5e4",
          "url": "https://github.com/andrewheberle/flarefs/commit/753265d9557dab7104c9a2ced686fef24ad81eee"
        },
        "date": 1797307217000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5066,
            "range": "p90 +18.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1221.6,
            "range": "p90 +0.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 226.5,
            "range": "p90 +1.4",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 96,
            "range": "p90 +0.1",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "460c13a20e71d4403dceb8d3d2286b30f5972368",
          "message": "feat(server): give a Volume a size, and count and push its Used space (#399)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T04:33:58Z",
          "tree_id": "70975ac6573ee5edce1012722ca0e16eb6a5cfe0",
          "url": "https://github.com/andrewheberle/flarefs/commit/460c13a20e71d4403dceb8d3d2286b30f5972368"
        },
        "date": 1797309242000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4956.8,
            "range": "p90 +223.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1231.3,
            "range": "p90 +146.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 296.1,
            "range": "p90 +60.1",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 91.7,
            "range": "p90 +48.4",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "22bd00f245a2b756fa21ceb746b05a56843d6eb8",
          "message": "docs: describe FlareFS as a multi-user file system on Workers, Durable Objects and R2 (#401)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T07:29:45Z",
          "tree_id": "0c6323aa6667e351de384a4bbb13fc9a42cb04ed",
          "url": "https://github.com/andrewheberle/flarefs/commit/22bd00f245a2b756fa21ceb746b05a56843d6eb8"
        },
        "date": 1797319788000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5023.1,
            "range": "p90 +111.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1193.1,
            "range": "p90 +12.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 275.8,
            "range": "p90 +164.4",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 228.3,
            "range": "p90 +61.0",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "a6efffd082a061836aa4e95ee6915d5455e349b4",
          "message": "feat(client): show a Volume's free space and refuse growth past its size (#400)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T07:32:07Z",
          "tree_id": "7bac39b315f60bb1f35a668bd5ada4081a51d203",
          "url": "https://github.com/andrewheberle/flarefs/commit/a6efffd082a061836aa4e95ee6915d5455e349b4"
        },
        "date": 1797319931000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5045.1,
            "range": "p90 +43.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1229.3,
            "range": "p90 +7.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 338.4,
            "range": "p90 +7.8",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 115.1,
            "range": "p90 +44.6",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "339930010+shrew-releaser[bot]@users.noreply.github.com",
            "name": "shrew-releaser[bot]",
            "username": "shrew-releaser[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "bc41022d97b3cbcaa454b60b32f2ed7072ee926d",
          "message": "chore(release): v0.6.0 (#374)\n\nCo-authored-by: shrew-releaser[bot] <339930010+shrew-releaser[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-15T08:14:10Z",
          "tree_id": "bc8a3196aa51485102b87e22a52bf36892cf2516",
          "url": "https://github.com/andrewheberle/flarefs/commit/bc41022d97b3cbcaa454b60b32f2ed7072ee926d"
        },
        "date": 1797322453000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5103.3,
            "range": "p90 +77.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1206.8,
            "range": "p90 +48.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 263.3,
            "range": "p90 +52.9",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 175.3,
            "range": "p90 +98.4",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "b6959fcc0b09f85270b6ffb8c724c54a0e03d2b1",
          "message": "test(client): run stress-ng against a mount in a non-gating posix job (#405)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T10:56:44Z",
          "tree_id": "b6d6875fc5e4dd536a0864e7dc63b5fa0d52b8b9",
          "url": "https://github.com/andrewheberle/flarefs/commit/b6959fcc0b09f85270b6ffb8c724c54a0e03d2b1"
        },
        "date": 1797332208000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4993.7,
            "range": "p90 +7.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1214.2,
            "range": "p90 +2.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 230.5,
            "range": "p90 +2.0",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 92.3,
            "range": "p90 +2.0",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "8770812b7444766152687ecfbc710dff39fffe82",
          "message": "test(client): run pjdfstest against a mount in the posix job (#408)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T12:03:54Z",
          "tree_id": "08ee0f862d3cf20bd705bd11d76ae165e869c62e",
          "url": "https://github.com/andrewheberle/flarefs/commit/8770812b7444766152687ecfbc710dff39fffe82"
        },
        "date": 1797336238000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5073.4,
            "range": "p90 +29.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1222.3,
            "range": "p90 +7.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 227.7,
            "range": "p90 +2.9",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 101.1,
            "range": "p90 +0.4",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "45c5eea12dfd4c2d9587504ad4288a348d66ffc5",
          "message": "test(client): run winfsp-tests against a mount in a posix (windows) job (#409)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T13:09:56Z",
          "tree_id": "67676db112900898b3dc074b1d9b1cd69e73c0f6",
          "url": "https://github.com/andrewheberle/flarefs/commit/45c5eea12dfd4c2d9587504ad4288a348d66ffc5"
        },
        "date": 1797340200000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4992.4,
            "range": "p90 +7.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1243.9,
            "range": "p90 +139.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 334.4,
            "range": "p90 +177.9",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 88.8,
            "range": "p90 +35.3",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "b48fed8fcb641ad95cf9e754fee65d3e8c184c06",
          "message": "chore(deps): update dependency vite to v8.4.4 (#410)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-15T13:20:42Z",
          "tree_id": "6df2db25b478b0d914cd20594bcac4f3b121ce2b",
          "url": "https://github.com/andrewheberle/flarefs/commit/b48fed8fcb641ad95cf9e754fee65d3e8c184c06"
        },
        "date": 1797340845000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4983,
            "range": "p90 +80.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1213.8,
            "range": "p90 +13.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 229.2,
            "range": "p90 +2.6",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 96.7,
            "range": "p90 +0.5",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "a21165430d252adce853b53c710b5197043d392d",
          "message": "fix(client): keep an allocation size asked for on Windows (#412)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-15T14:27:56Z",
          "tree_id": "358dd9199b4b6753d0f91c1384d7aa6ea89583dd",
          "url": "https://github.com/andrewheberle/flarefs/commit/a21165430d252adce853b53c710b5197043d392d"
        },
        "date": 1797344880000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5005.6,
            "range": "p90 +124.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1230.7,
            "range": "p90 +80.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 229.2,
            "range": "p90 +1.1",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 96.2,
            "range": "p90 +5.6",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "2c1b23b2d113b5844f8df97f1b63734cd0300739",
          "message": "docs: a Session renews its sign-in in place (ADR 0041) (#415)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T00:40:21Z",
          "tree_id": "e4c3a8c1c64f8968fe7e3ea189c007ca8294c130",
          "url": "https://github.com/andrewheberle/flarefs/commit/2c1b23b2d113b5844f8df97f1b63734cd0300739"
        },
        "date": 1797381624000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5016.8,
            "range": "p90 +240.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1203.3,
            "range": "p90 +8.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 226,
            "range": "p90 +151.3",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 84.1,
            "range": "p90 +3.1",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "f96115ab0c82c03ff4f37fa8272c3627295a9e5f",
          "message": "chore(docs): change whats allowed for PR descriptions (#419)",
          "timestamp": "2026-12-16T01:20:18Z",
          "tree_id": "4039c1f1d063e3d7a84dd3b518944acc57a59ab5",
          "url": "https://github.com/andrewheberle/flarefs/commit/f96115ab0c82c03ff4f37fa8272c3627295a9e5f"
        },
        "date": 1797384021000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5052.8,
            "range": "p90 +6.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1200.4,
            "range": "p90 +16.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 352.6,
            "range": "p90 +43.5",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 91.1,
            "range": "p90 +49.3",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "0649cb7328026a578928d809cba41e1ab08f151c",
          "message": "docs: a file has one name (ADR 0042) (#422)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T01:58:10Z",
          "tree_id": "e08b4aaa48d2ea98bb086f848afd8004c4a5e22b",
          "url": "https://github.com/andrewheberle/flarefs/commit/0649cb7328026a578928d809cba41e1ab08f151c"
        },
        "date": 1797386293000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5077.2,
            "range": "p90 +15.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1340.2,
            "range": "p90 +13.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 226.4,
            "range": "p90 +71.0",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 83.4,
            "range": "p90 +1.6",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "8e404fff2cfbf6bb964e9956d459e8d0b9e3723e",
          "message": "chore: add runing file (#418)",
          "timestamp": "2026-12-16T02:19:28Z",
          "tree_id": "e3d861dd1026550b2b964f60a1e2680540fd7bc5",
          "url": "https://github.com/andrewheberle/flarefs/commit/8e404fff2cfbf6bb964e9956d459e8d0b9e3723e"
        },
        "date": 1797387574000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5066.5,
            "range": "p90 +121.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1224.2,
            "range": "p90 +11.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 225.8,
            "range": "p90 +2.1",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 93.6,
            "range": "p90 +1.5",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "466ec088c93793e6c29e35e13b5fa0f350d69aab",
          "message": "feat(web): leave hidden files and dotfiles out of listings (#423)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T02:27:00Z",
          "tree_id": "c8e78756345caea618d86ed27f8b77eef04751d0",
          "url": "https://github.com/andrewheberle/flarefs/commit/466ec088c93793e6c29e35e13b5fa0f350d69aab"
        },
        "date": 1797388024000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4990.7,
            "range": "p90 +114.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1213.8,
            "range": "p90 +21.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 227.6,
            "range": "p90 +1.0",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 92.5,
            "range": "p90 +0.2",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "2e5d71c4df2f8547b37e602ff5e9bc1d13ee41ab",
          "message": "feat(client): show dotfiles as hidden on Windows (#424)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T05:55:01Z",
          "tree_id": "87b593db0ae59cde4ffc7efb043e1e07ccc2c3f6",
          "url": "https://github.com/andrewheberle/flarefs/commit/2e5d71c4df2f8547b37e602ff5e9bc1d13ee41ab"
        },
        "date": 1797400504000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5052.4,
            "range": "p90 +62.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1222.7,
            "range": "p90 +136.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 356.9,
            "range": "p90 +46.3",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 100.8,
            "range": "p90 +182.5",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "6f69748054fcdc37a0ac1a3ec43294c533a8427e",
          "message": "ci: save a core dump when stress-ng crashes (#425)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T06:37:48Z",
          "tree_id": "f1eef79f829d9af4a08a13c550db81e185a7a3e0",
          "url": "https://github.com/andrewheberle/flarefs/commit/6f69748054fcdc37a0ac1a3ec43294c533a8427e"
        },
        "date": 1797403072000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5050.7,
            "range": "p90 +135.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1200.3,
            "range": "p90 +48.6",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 271,
            "range": "p90 +279.6",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 82,
            "range": "p90 +16.7",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "1dfd1c22add721526cb1c3c379e376fb6aa8085c",
          "message": "test(client): run stress-ng's fstat and fpunch against a mount (#426)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T07:11:16Z",
          "tree_id": "faf0e94c5a5900557795cbcf8a81864ef18ece2f",
          "url": "https://github.com/andrewheberle/flarefs/commit/1dfd1c22add721526cb1c3c379e376fb6aa8085c"
        },
        "date": 1797405080000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5050.5,
            "range": "p90 +82.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1199.4,
            "range": "p90 +13.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 227,
            "range": "p90 +0.7",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 94.4,
            "range": "p90 +3.0",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "59a9473b7d3d066034e30c693d09edcbc453159c",
          "message": "fix(client): keep a file usable on Linux after it's unlinked while open (#427)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T09:17:21Z",
          "tree_id": "f0b71ea1de44334ed8f1964a675d670432f4adb7",
          "url": "https://github.com/andrewheberle/flarefs/commit/59a9473b7d3d066034e30c693d09edcbc453159c"
        },
        "date": 1797412645000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5053.1,
            "range": "p90 +43.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1228,
            "range": "p90 +15.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 228.2,
            "range": "p90 +1.9",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 99.9,
            "range": "p90 +1.7",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "982f7e4bf8233549f778f580e3ce5fe4b9a3ad82",
          "message": "test(server): budget what a large file's Commit costs (#430)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T10:44:34Z",
          "tree_id": "267801b41ce33f9ecc97712eb3d8799a3504a914",
          "url": "https://github.com/andrewheberle/flarefs/commit/982f7e4bf8233549f778f580e3ce5fe4b9a3ad82"
        },
        "date": 1797417878000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5215.4,
            "range": "p90 +98.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1210.6,
            "range": "p90 +10.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 362.1,
            "range": "p90 +168.0",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 98.6,
            "range": "p90 +33.8",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "28958e0ee19afed1320686ccfed06d9245981026",
          "message": "ci: stop the chown stressor and the scenario suite failing on timing (#431)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T11:14:23Z",
          "tree_id": "0806a42dc8c0b685858f9e503884def51f3a6138",
          "url": "https://github.com/andrewheberle/flarefs/commit/28958e0ee19afed1320686ccfed06d9245981026"
        },
        "date": 1797419667000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5061.1,
            "range": "p90 +4.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1208.4,
            "range": "p90 +74.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 280.2,
            "range": "p90 +128.1",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 84.3,
            "range": "p90 +0.1",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "773bebd944f8240f45da811316f5b53b0d093ee0",
          "message": "chore(deps): update dependency @cloudflare/vitest-plugin to v1.12.0 (#428)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-16T11:52:56Z",
          "tree_id": "26526d613f3e8a1b0814e07e1cdd16eab4f551a2",
          "url": "https://github.com/andrewheberle/flarefs/commit/773bebd944f8240f45da811316f5b53b0d093ee0"
        },
        "date": 1797421980000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5085.3,
            "range": "p90 +73.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1205.5,
            "range": "p90 +8.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 310,
            "range": "p90 +99.0",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 99.7,
            "range": "p90 +46.1",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "7781a2543126c4bfb97645ec26c4bb4660ca6c34",
          "message": "chore: enhance README with additional badges (#432)",
          "timestamp": "2026-12-16T12:05:10Z",
          "tree_id": "1e846233a79c80deee7168e6157d8e3433d6be09",
          "url": "https://github.com/andrewheberle/flarefs/commit/7781a2543126c4bfb97645ec26c4bb4660ca6c34"
        },
        "date": 1797422713000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5071.7,
            "range": "p90 +99.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1214.2,
            "range": "p90 +1.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 296.3,
            "range": "p90 +39.2",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 156.4,
            "range": "p90 +0.4",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "55f1b0fc75902bb961a03c0f0719af6facc70d69",
          "message": "chore(deps): update dependency wrangler to v4.174.0 (#429)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-16T12:05:33Z",
          "tree_id": "e124d8f3c0f125728fb05a89584416e360cd4b15",
          "url": "https://github.com/andrewheberle/flarefs/commit/55f1b0fc75902bb961a03c0f0719af6facc70d69"
        },
        "date": 1797422737000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4999.8,
            "range": "p90 +115.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1192.6,
            "range": "p90 +16.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 359,
            "range": "p90 +103.6",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 74.5,
            "range": "p90 +0.6",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "35becb5fd1540c2afc48724d9e1dc8ed9178a76b",
          "message": "docs: warn that writing a database from two machines can lose data (#437)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-16T14:15:48Z",
          "tree_id": "16d1cc654a6c8be79778d3701a1e94ab8e373503",
          "url": "https://github.com/andrewheberle/flarefs/commit/35becb5fd1540c2afc48724d9e1dc8ed9178a76b"
        },
        "date": 1797430552000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5184.6,
            "range": "p90 +134.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1209.5,
            "range": "p90 +10.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 431.7,
            "range": "p90 +5.1",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 73.9,
            "range": "p90 +4.8",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "009d5c3f2c644182127f8673b5a2214e51085894",
          "message": "feat(server): take service keys with the mcp scope at /mcp (#438)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T02:45:33Z",
          "tree_id": "8af2d7c72ae3949592a538b2e98f18ee5038d7c5",
          "url": "https://github.com/andrewheberle/flarefs/commit/009d5c3f2c644182127f8673b5a2214e51085894"
        },
        "date": 1797475537000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5111.4,
            "range": "p90 +127.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1211.8,
            "range": "p90 +127.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 328.7,
            "range": "p90 +32.7",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 147.9,
            "range": "p90 +30.6",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "f55ec31b0279f4874c5c11f710ccac516e05fe09",
          "message": "fix(client): fail an open file whose content another machine changed (#441)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T04:16:56Z",
          "tree_id": "d742a7bac397da648ddb3c016c3aeb89fdd63ab6",
          "url": "https://github.com/andrewheberle/flarefs/commit/f55ec31b0279f4874c5c11f710ccac516e05fe09"
        },
        "date": 1797481020000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5170.8,
            "range": "p90 +147.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1220,
            "range": "p90 +23.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 301.4,
            "range": "p90 +140.4",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 76.6,
            "range": "p90 +10.0",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "21ab407d855a3383e4b8dc8658097028033196c5",
          "message": "fix(server)!: let only one Session at a time have a file open for writing (#442)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T06:01:40Z",
          "tree_id": "81a1bb1d1a6c5693e2d9a5458d5cab202f955da2",
          "url": "https://github.com/andrewheberle/flarefs/commit/21ab407d855a3383e4b8dc8658097028033196c5"
        },
        "date": 1797487304000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5071.5,
            "range": "p90 +46.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1213.7,
            "range": "p90 +7.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 316.9,
            "range": "p90 +205.8",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 73.9,
            "range": "p90 +10.8",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "3b60b94f622b8e17248d53871a3633e5da1d014e",
          "message": "docs: record ADR 0044, a tray app that shows each mount and signs the user back in (#452)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T07:28:10Z",
          "tree_id": "09ac04ee6ed7cbfcd1f9394e21f556c1dd2f36ff",
          "url": "https://github.com/andrewheberle/flarefs/commit/3b60b94f622b8e17248d53871a3633e5da1d014e"
        },
        "date": 1797492493000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5036.1,
            "range": "p90 +108.0",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1207.1,
            "range": "p90 +1.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 429.7,
            "range": "p90 +27.8",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 75.9,
            "range": "p90 +22.2",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "248c8bb82e52c22e9c880d314ed563509a91278b",
          "message": "feat(server): renew a Session's sign-in over its WebSocket (#443)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T07:43:51Z",
          "tree_id": "879d075cb590e54d1bbd27c47ac6deb16bae31ee",
          "url": "https://github.com/andrewheberle/flarefs/commit/248c8bb82e52c22e9c880d314ed563509a91278b"
        },
        "date": 1797493435000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5021.5,
            "range": "p90 +66.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1203.9,
            "range": "p90 +16.7",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 223.7,
            "range": "p90 +26.6",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 75.6,
            "range": "p90 +1.2",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "86420a7797e89f82bb36073ba5353fcaf597140b",
          "message": "fix(client): fail a flush waiting on a Commit that went to a Conflicted copy (#455)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T09:10:55Z",
          "tree_id": "307cb773dc5459fc49bdc50cd8fd86be746393c9",
          "url": "https://github.com/andrewheberle/flarefs/commit/86420a7797e89f82bb36073ba5353fcaf597140b"
        },
        "date": 1797498659000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5058,
            "range": "p90 +54.9",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1218.6,
            "range": "p90 +11.3",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 378.1,
            "range": "p90 +38.0",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 191.8,
            "range": "p90 +1.0",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "4f6088fc5fc79b74868b01d2f5a86fb54675db46",
          "message": "feat(client): renew a Session's sign-in in place (#454)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T09:37:59Z",
          "tree_id": "f3bfac4bf50c57b2f45009d9bdf3b6a196b44d9d",
          "url": "https://github.com/andrewheberle/flarefs/commit/4f6088fc5fc79b74868b01d2f5a86fb54675db46"
        },
        "date": 1797500283000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5014.6,
            "range": "p90 +76.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1227.7,
            "range": "p90 +136.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 224.7,
            "range": "p90 +0.1",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 81.2,
            "range": "p90 +0.4",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "ebd447310dd7aa6853877afd9a02921f1c1a8e69",
          "message": "feat(web): renew a Session's sign-in through a Worker route (#456)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T10:42:01Z",
          "tree_id": "4a7a775b2523bbd41c70f169418afb6a4963b5b5",
          "url": "https://github.com/andrewheberle/flarefs/commit/ebd447310dd7aa6853877afd9a02921f1c1a8e69"
        },
        "date": 1797504126000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5099.5,
            "range": "p90 +67.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1213.5,
            "range": "p90 +67.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 255,
            "range": "p90 +157.7",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 76.7,
            "range": "p90 +14.2",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "737b08b4782226a47a5efa73e137eac94684666c",
          "message": "feat(server): keep a dropped Session's Handles for 90 s, and resume it on reconnect (#458)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-17T14:15:16Z",
          "tree_id": "667af49ba410c89f118347016579d19885d5b6d4",
          "url": "https://github.com/andrewheberle/flarefs/commit/737b08b4782226a47a5efa73e137eac94684666c"
        },
        "date": 1797516921000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5064.7,
            "range": "p90 +12.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1203.7,
            "range": "p90 +7.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 228.3,
            "range": "p90 +2.1",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 81.4,
            "range": "p90 +14.9",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "f92286b67a9912504e0e50a83d70f7c00c88b868",
          "message": "fix(client): rewinddir, long names and truncation times on Linux (#460)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T00:12:49Z",
          "tree_id": "dcca053e714b363d33d08bc3858ab874074120d1",
          "url": "https://github.com/andrewheberle/flarefs/commit/f92286b67a9912504e0e50a83d70f7c00c88b868"
        },
        "date": 1797552773000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5054.8,
            "range": "p90 +34.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1239.1,
            "range": "p90 +138.4",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 225.2,
            "range": "p90 +1.5",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 80.2,
            "range": "p90 +0.6",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "b907bc4ba3e94486efbe3825dabf42d3049de73d",
          "message": "fix: show a folder's new times after a name in it changes (#464)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T02:49:55Z",
          "tree_id": "0c71147a849fdf77544669d118d0970c8e0d634c",
          "url": "https://github.com/andrewheberle/flarefs/commit/b907bc4ba3e94486efbe3825dabf42d3049de73d"
        },
        "date": 1797562198000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5088.5,
            "range": "p90 +6.1",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1244.8,
            "range": "p90 +130.5",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 344.8,
            "range": "p90 +190.0",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 78.6,
            "range": "p90 +165.5",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "d03d48454dc4411cfce0847aa444dcaad7d701fe",
          "message": "test(client): record Renews in the order they were written (#467)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T03:49:14Z",
          "tree_id": "61510fc1e3bf131d3d00d59a85d71b013cd4e6ca",
          "url": "https://github.com/andrewheberle/flarefs/commit/d03d48454dc4411cfce0847aa444dcaad7d701fe"
        },
        "date": 1797565757000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 5059.4,
            "range": "p90 +33.8",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1218.8,
            "range": "p90 +16.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 227.3,
            "range": "p90 +0.3",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 80.9,
            "range": "p90 +3.4",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "339930010+shrew-releaser[bot]@users.noreply.github.com",
            "name": "shrew-releaser[bot]",
            "username": "shrew-releaser[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "52873fb61f24bf6b08b557089e801ae141768cb9",
          "message": "chore(release): v0.7.0 (#413)\n\nCo-authored-by: shrew-releaser[bot] <339930010+shrew-releaser[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-18T04:15:40Z",
          "tree_id": "f7c75f4adbcb2638734c96e7257619a6ed7eb078",
          "url": "https://github.com/andrewheberle/flarefs/commit/52873fb61f24bf6b08b557089e801ae141768cb9"
        },
        "date": 1797567343000,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "unit": "ms",
            "value": 4977.3,
            "range": "p90 +99.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "unit": "ms",
            "value": 1227.4,
            "range": "p90 +161.2",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "unit": "ms",
            "value": 228.4,
            "range": "p90 +2.4",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "unit": "ms",
            "value": 83.6,
            "range": "p90 +10.7",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
      },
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
          "id": "1727695dfc715f3eeae7abcb992572f8a5b1c407",
          "message": "ci(client): chart headline scenario times for the README (#474)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T06:54:28Z",
          "tree_id": "c7817bba565b44a6fb9c9381dcefbfa984adb794",
          "url": "https://github.com/andrewheberle/flarefs/commit/1727695dfc715f3eeae7abcb992572f8a5b1c407"
        },
        "date": 1797578249227,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4977.2,
            "range": "p90 +124.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1216,
            "range": "p90 +557.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 432.2,
            "range": "p90 +14.6",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 75.4,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "abc4ef519698665194b44ab915a11b354fa96923",
          "message": "ci(client): keep an action's history when its noisy mark changes (#476)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T08:29:42Z",
          "tree_id": "5123c5ef86d503217ad9561c8ee744b74f5eeffd",
          "url": "https://github.com/andrewheberle/flarefs/commit/abc4ef519698665194b44ab915a11b354fa96923"
        },
        "date": 1797583976339,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5195.9,
            "range": "p90 +12.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1213,
            "range": "p90 +866.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 430.7,
            "range": "p90 +5.9",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 75.5,
            "range": "p90 +13.2",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "b1f7d08a01bf0541228a7c4a8f43cb6bd2e151e1",
          "message": "chore(deps): group the MCP SDK's packages in Renovate (#477)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T08:36:33Z",
          "tree_id": "9e40643ada137dd713a1ed951fb8dacbe7bc3aed",
          "url": "https://github.com/andrewheberle/flarefs/commit/b1f7d08a01bf0541228a7c4a8f43cb6bd2e151e1"
        },
        "date": 1797584432627,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5048.9,
            "range": "p90 +109.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1200.6,
            "range": "p90 +478.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 397.8,
            "range": "p90 +37.1",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 77.6,
            "range": "p90 +20.5",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "258078a6d27020a57758df9a2da21ef3003667bd",
          "message": "fix(client): refuse an open for writing without waiting to log who has the file open (#475)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T16:57:44+08:00",
          "tree_id": "93ae40709a830a58ad7325a7005ff13121004c3a",
          "url": "https://github.com/andrewheberle/flarefs/commit/258078a6d27020a57758df9a2da21ef3003667bd"
        },
        "date": 1797585645693,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5062.8,
            "range": "p90 +103.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1356.6,
            "range": "p90 +158.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 446.6,
            "range": "p90 +49.2",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 75.2,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "cdce6cc91e58a2c9174ae68b1a6749b24b725c04",
          "message": "perf(server): check only the chunks a Commit's base Generation lacks (#481)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T10:17:34Z",
          "tree_id": "759ce4f63debe12b8ba4181e8e11067da3d47503",
          "url": "https://github.com/andrewheberle/flarefs/commit/cdce6cc91e58a2c9174ae68b1a6749b24b725c04"
        },
        "date": 1797590599282,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4983.8,
            "range": "p90 +122.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1248.5,
            "range": "p90 +491.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 298,
            "range": "p90 +57.5",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 121.9,
            "range": "p90 +3.6",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "a029a2de154fb996300352f755eaed2f68a8100a",
          "message": "perf(server): share extent pages between Generations (#482)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T11:57:40Z",
          "tree_id": "e8fa40165e77e4ab7262bf992c2ac40a7308ca29",
          "url": "https://github.com/andrewheberle/flarefs/commit/a029a2de154fb996300352f755eaed2f68a8100a"
        },
        "date": 1797596440161,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5018.3,
            "range": "p90 +7.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1222.1,
            "range": "p90 +247.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 364.7,
            "range": "p90 +153.4",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 69.9,
            "range": "p90 +3.2",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "3c1e81a475d4bb93c2979071ff1876b45019494b",
          "message": "perf(server): move stored extent lists to shared pages (#485)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T13:01:25Z",
          "tree_id": "20c1112d797c81fee273cb969066c8c849915dbf",
          "url": "https://github.com/andrewheberle/flarefs/commit/3c1e81a475d4bb93c2979071ff1876b45019494b"
        },
        "date": 1797600293023,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5097.2,
            "range": "p90 +98.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1304.3,
            "range": "p90 +66.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 267.1,
            "range": "p90 +50.6",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 110.2,
            "range": "p90 +4.7",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "35e0643b136ed22f73c826cb72c5345e40096d0a",
          "message": "fix(deps): update module github.com/coder/websocket to v1.8.17 (#483)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-18T22:03:53+08:00",
          "tree_id": "cd28a8c588d203323c7522c67fb185b00baf3d52",
          "url": "https://github.com/andrewheberle/flarefs/commit/35e0643b136ed22f73c826cb72c5345e40096d0a"
        },
        "date": 1797605314778,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5081.8,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1188.8,
            "range": "p90 +30.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 356,
            "range": "p90 +95.8",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 70.2,
            "range": "p90 +36.6",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "e655d22764a9b37712b6904ab478916c46f3e05a",
          "message": "fix(deps): update mcp typescript sdk to v2.6.0 (#479)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-18T22:04:13+08:00",
          "tree_id": "cdfabcec296fc2df71c2a4cf50d0d41a8919694c",
          "url": "https://github.com/andrewheberle/flarefs/commit/e655d22764a9b37712b6904ab478916c46f3e05a"
        },
        "date": 1797605947712,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5048.3,
            "range": "p90 +48.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1219.2,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 225.5,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 72.5,
            "range": "p90 +1.2",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "1e1253841e6221b00187e0647d16b68afb68db12",
          "message": "chore(deps): update dependency @playwright/test to v1.66.1 (#465)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-18T22:04:33+08:00",
          "tree_id": "062574b62118e9728a74d1284760bad684d7edfa",
          "url": "https://github.com/andrewheberle/flarefs/commit/1e1253841e6221b00187e0647d16b68afb68db12"
        },
        "date": 1797606147266,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5097.7,
            "range": "p90 +24.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1215.5,
            "range": "p90 +7.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 225.8,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 72.4,
            "range": "p90 +3.2",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "242d73e10c5e8429ef3469bec9718e360d21cd9b",
          "message": "feat(server): accept Commits that send only the extents that changed (#487)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T14:28:18Z",
          "tree_id": "4cdd34f6f379e47bccc8b843c5905889e3e0bf46",
          "url": "https://github.com/andrewheberle/flarefs/commit/242d73e10c5e8429ef3469bec9718e360d21cd9b"
        },
        "date": 1797607278941,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4956.7,
            "range": "p90 +4.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1215.5,
            "range": "p90 +144.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 227.5,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 71.4,
            "range": "p90 +21.6",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "5f946ef84dc7651f94cebfb1ba97e2aa28e51bb0",
          "message": "fix(deps): update dependency @cloudflare/workers-oauth-provider to v1.5.0 (#463)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-18T23:10:39+08:00",
          "tree_id": "987509860acac9c7ab7dd838ceb22e7b3d859665",
          "url": "https://github.com/andrewheberle/flarefs/commit/5f946ef84dc7651f94cebfb1ba97e2aa28e51bb0"
        },
        "date": 1797608351018,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5087.4,
            "range": "p90 +17.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1238.2,
            "range": "p90 +151.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 229.3,
            "range": "p90 +19.7",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 74.3,
            "range": "p90 +0.1",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "574a8a72c96007859107c841e2353e6da696c9e7",
          "message": "chore(deps): update dependency @cloudflare/vitest-plugin to v1.13.0 (#439)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-18T23:14:30+08:00",
          "tree_id": "15e2e5773f48635d572d925e6262efab4c12d4bb",
          "url": "https://github.com/andrewheberle/flarefs/commit/574a8a72c96007859107c841e2353e6da696c9e7"
        },
        "date": 1797608927449,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4971.2,
            "range": "p90 +19.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1220.2,
            "range": "p90 +16.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 229.3,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 73.6,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "2d8362ff4b6259c354a44b036d20adbc6ece5e58",
          "message": "perf(client): send only the extents that changed in a Commit (#489)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-18T15:55:31Z",
          "tree_id": "4f08b2b1e4b32d112841f266d46efd62d8a0a383",
          "url": "https://github.com/andrewheberle/flarefs/commit/2d8362ff4b6259c354a44b036d20adbc6ece5e58"
        },
        "date": 1797610815517,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5088,
            "range": "p90 +84.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1208.8,
            "range": "p90 +554.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 341.8,
            "range": "p90 +46.8",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 62.7,
            "range": "p90 +177.1",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "7a4434bd9a1ba04a6f0cf44c7a4229ac9af84f70",
          "message": "perf: read only what changed in a file's extents since the client's copy (#490)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T01:12:09Z",
          "tree_id": "b6ae7ff44bd519eadeb3929cbfaa060a6f7f1f93",
          "url": "https://github.com/andrewheberle/flarefs/commit/7a4434bd9a1ba04a6f0cf44c7a4229ac9af84f70"
        },
        "date": 1797644176503,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4984.4,
            "range": "p90 +183.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1218.9,
            "range": "p90 +381.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 342.6,
            "range": "p90 +114.3",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 62.5,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "392b27a7c94155a03922f6ce4b1cea12cf704ec0",
          "message": "feat: give a Volume an Incarnation, and react in the client when a Rollback changes it (#493)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T04:01:46Z",
          "tree_id": "8c928901849de66cef2ede02c3544c3304cb1768",
          "url": "https://github.com/andrewheberle/flarefs/commit/392b27a7c94155a03922f6ce4b1cea12cf704ec0"
        },
        "date": 1797654372005,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5186.2,
            "range": "p90 +214.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1231.4,
            "range": "p90 +451.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 384.2,
            "range": "p90 +7.6",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 66,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "fc3b3b2c081c0e0895e67458d02b3b90244381b3",
          "message": "feat(server): let the operator roll a Volume back to a moment in the last 30 days (#495)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T05:50:20Z",
          "tree_id": "039bb779cd3446b0322e1a5de915ccf44ed4c372",
          "url": "https://github.com/andrewheberle/flarefs/commit/fc3b3b2c081c0e0895e67458d02b3b90244381b3"
        },
        "date": 1797660848397,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4939.9,
            "range": "p90 +53.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1348.4,
            "range": "p90 +626.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 449.2,
            "range": "p90 +56.7",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 61.2,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "0ade5c4ba7383e89fbcd123affaf44ec18f8bdba",
          "message": "feat(server): export a Volume, sealed, for Backups (#497)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T07:48:07Z",
          "tree_id": "42ec23ffadc46e09ae131b32292801083e582121",
          "url": "https://github.com/andrewheberle/flarefs/commit/0ade5c4ba7383e89fbcd123affaf44ec18f8bdba"
        },
        "date": 1797667946501,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5128.1,
            "range": "p90 +45.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1224.5,
            "range": "p90 +129.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 328.4,
            "range": "p90 +108.4",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 63.6,
            "range": "p90 +8.3",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "058b71e60d517407309203c05a2fc4461641f758",
          "message": "chore(deps): update debian:trixie docker digest to a6a49c7 (#494)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-19T16:16:59+08:00",
          "tree_id": "17dc5edee46017ed31f734738af1e288fd4c2fc3",
          "url": "https://github.com/andrewheberle/flarefs/commit/058b71e60d517407309203c05a2fc4461641f758"
        },
        "date": 1797669961208,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5039.8,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1215.6,
            "range": "p90 +20.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 225.8,
            "range": "p90 +23.6",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 64.9,
            "range": "p90 +1.6",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "c20a882f291a6dfb291725c588c781df29349c5d",
          "message": "chore(deps): update actions/create-github-app-token action to v3.5.0 (#492)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-19T16:17:26+08:00",
          "tree_id": "91def05078617b68aeb5c9f8b8f3c48e5c2ccab2",
          "url": "https://github.com/andrewheberle/flarefs/commit/c20a882f291a6dfb291725c588c781df29349c5d"
        },
        "date": 1797669990239,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5039.2,
            "range": "p90 +71.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1197.9,
            "range": "p90 +5.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 351.2,
            "range": "p90 +94.3",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 62.4,
            "range": "p90 +0.2",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "5018104982655bfde9cdd3a81b93e1d7c4407474",
          "message": "chore(deps): update googleapis/release-please-action action to v5.0.4 (#491)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-19T16:17:58+08:00",
          "tree_id": "4bab545e9fc03a1980fda40427992182a1841a42",
          "url": "https://github.com/andrewheberle/flarefs/commit/5018104982655bfde9cdd3a81b93e1d7c4407474"
        },
        "date": 1797670169249,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5038.6,
            "range": "p90 +52.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1206,
            "range": "p90 +148.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 229,
            "range": "p90 +1.3",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 67.8,
            "range": "p90 +4.9",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "89f63bdc65b20fd3a4491f56fab8499a83f0dd4e",
          "message": "feat(client): take Backups of a Volume into a local folder (#498)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T09:17:07Z",
          "tree_id": "ba3df52e072678c36319d435e1da3cd15577877b",
          "url": "https://github.com/andrewheberle/flarefs/commit/89f63bdc65b20fd3a4491f56fab8499a83f0dd4e"
        },
        "date": 1797673297993,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5084.8,
            "range": "p90 +218.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1219.1,
            "range": "p90 +126.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 355,
            "range": "p90 +43.4",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 62.7,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "4a7536a25251958ee4ef9c7506e3ba6679973d64",
          "message": "feat(client): schedule Backups with systemd units and a container image (#500)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T09:56:28Z",
          "tree_id": "0d24f788b364c35182aefda7053e2766621397e2",
          "url": "https://github.com/andrewheberle/flarefs/commit/4a7536a25251958ee4ef9c7506e3ba6679973d64"
        },
        "date": 1797675660422,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 4981.8,
            "range": "p90 +114.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1232,
            "range": "p90 +137.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 226.3,
            "range": "p90 +0.8",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 64.9,
            "range": "p90 +12.7",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "bfa61c9631e4ceee04520b8fc8e1b551674a75a9",
          "message": "docs: settle restoring files from a Backup, and repairing lost chunks (#502)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T18:03:58+08:00",
          "tree_id": "68f1d5a15359f92c0c3dc4cfc9169304440720e6",
          "url": "https://github.com/andrewheberle/flarefs/commit/bfa61c9631e4ceee04520b8fc8e1b551674a75a9"
        },
        "date": 1797676087743,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5167.1,
            "range": "p90 +30.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1395.5,
            "range": "p90 +107.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 302,
            "range": "p90 +80.8",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 159.1,
            "range": "p90 +88.7",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "2bac1addd38fe162dbfd2d619776309a234da4a0",
          "message": "feat(client): list the snapshots and files in a Backup (#503)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T11:05:38Z",
          "tree_id": "81ba609364b517bfeb447a9fb6dd885b05ba5ada",
          "url": "https://github.com/andrewheberle/flarefs/commit/2bac1addd38fe162dbfd2d619776309a234da4a0"
        },
        "date": 1797679779763,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5035.3,
            "range": "p90 +57.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1216.4,
            "range": "p90 +421.6",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 228,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 65.5,
            "range": "p90 +1.5",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "71afd0a0cf7ccf29b344486b1ee50692b6b568a3",
          "message": "test(client): hold a chunk request from the server until its cost has nearly passed (#518)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T12:03:19Z",
          "tree_id": "1ba62589bb55c2a75cf522e353cc84edc42758f9",
          "url": "https://github.com/andrewheberle/flarefs/commit/71afd0a0cf7ccf29b344486b1ee50692b6b568a3"
        },
        "date": 1797683269961,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5248.9,
            "range": "p90 +104.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1259.4,
            "range": "p90 +78.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 371.9,
            "range": "p90 +67.8",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 63.4,
            "range": "p90 +87.7",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "bef7f8505286fd835e99fcbf704d3100cfe2ae84",
          "message": "feat(client): restore files from a Backup to a local folder (#517)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T12:20:36Z",
          "tree_id": "ee723e5ee04326cd09dd767719162dc27f68bac6",
          "url": "https://github.com/andrewheberle/flarefs/commit/bef7f8505286fd835e99fcbf704d3100cfe2ae84"
        },
        "date": 1797684409227,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5365.6,
            "range": "p90 +215.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1322.2,
            "range": "p90 +24.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 227.8,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 66.7,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "b0447658ff28227f6ade20fa170da25ed6f653b1",
          "message": "docs: settle Chunk passes for chunk requests (ADR 0046) (#522)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T20:30:10+08:00",
          "tree_id": "77d7e4aeb949564a597a7bb99aefef66af8b5cad",
          "url": "https://github.com/andrewheberle/flarefs/commit/b0447658ff28227f6ade20fa170da25ed6f653b1"
        },
        "date": 1797684951773,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5461.7,
            "range": "p90 +58.4",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1385.6,
            "range": "p90 +707.9",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 304.8,
            "range": "p90 +97.7",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 62.3,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "98ae883759fad2c03da1ba342c40a177a2e09c87",
          "message": "test(client): recalibrate the common proxy profile's upload cost (#521)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T12:36:43Z",
          "tree_id": "10d365f88647bab27c51888fe00fd81821bf5b17",
          "url": "https://github.com/andrewheberle/flarefs/commit/98ae883759fad2c03da1ba342c40a177a2e09c87"
        },
        "date": 1797685227335,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5133.7,
            "range": "p90 +86.3",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1174.2,
            "range": "p90 +14.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 228.5,
            "range": "p90 +3.8",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 65.7,
            "range": "p90 +0.9",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
      {
        "commit": {
          "author": {
            "email": "29139614+renovate[bot]@users.noreply.github.com",
            "name": "renovate[bot]",
            "username": "renovate[bot]"
          },
          "committer": {
            "email": "noreply@github.com",
            "name": "GitHub",
            "username": "web-flow"
          },
          "distinct": true,
          "id": "3e2140b51baa6c456d50359a94ff7b4dcd592768",
          "message": "chore(deps): update golangci/golangci-lint-action action to v10 (#520)\n\nCo-authored-by: renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>",
          "timestamp": "2026-12-19T21:20:01+08:00",
          "tree_id": "af31372cb09d639e8575e1d2b2d90723a1fd9695",
          "url": "https://github.com/andrewheberle/flarefs/commit/3e2140b51baa6c456d50359a94ff7b4dcd592768"
        },
        "date": 1797687867497,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5358.3,
            "range": "p90 +20.8",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1049.3,
            "range": "p90 +30.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 316.2,
            "range": "p90 +216.6",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 62.4,
            "range": "p90 +1.1",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "96b2d371001b28cf5549aeeae35ac42d8243b9cf",
          "message": "feat(client): restore files from a Backup into the Volume (#523)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T22:31:21+08:00",
          "tree_id": "30695d386d6ab97842a325785052cfcd4b891610",
          "url": "https://github.com/andrewheberle/flarefs/commit/96b2d371001b28cf5549aeeae35ac42d8243b9cf"
        },
        "date": 1797691929432,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5121.2,
            "range": "p90 +44.0",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1118.8,
            "range": "p90 +64.1",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 224.9,
            "range": "p90 +1.4",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 64.3,
            "range": "p90 +0.7",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "c582eb2fe80f754fce735d5606f8345d185a47e3",
          "message": "fix(server): answer a client's WebSocket close (#525)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T14:39:59Z",
          "tree_id": "aa6f1c958e104a5e349ea6bebb6afe36e29d7232",
          "url": "https://github.com/andrewheberle/flarefs/commit/c582eb2fe80f754fce735d5606f8345d185a47e3"
        },
        "date": 1797692252636,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5140.5,
            "range": "p90 +37.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1194.3,
            "range": "p90 +43.7",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 226.1,
            "range": "p90 +2.8",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 65.6,
            "range": "p90 +0.5",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      },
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
          "id": "2601888364c436567729a3331df377eabce55fe6",
          "message": "feat(server): authorize chunk requests by a Chunk pass, without KV (#524)\n\nCo-authored-by: Claude Opus 5.5 <noreply@anthropic.com>",
          "timestamp": "2026-12-19T15:06:54Z",
          "tree_id": "3200cbe1db0f89d0bcb4b361e94ba8b66d58f95c",
          "url": "https://github.com/andrewheberle/flarefs/commit/2601888364c436567729a3331df377eabce55fe6"
        },
        "date": 1797693933007,
        "tool": "customSmallerIsBetter",
        "benches": [
          {
            "name": "read-large-file-cold/read",
            "value": 5664.4,
            "range": "p90 +966.5",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file/flush-middle",
            "value": 1105.8,
            "range": "p90 +269.2",
            "unit": "ms",
            "extra": "3 runs, cold cache"
          },
          {
            "name": "write-large-file-warm/fill",
            "value": 224.8,
            "range": "p90 +0.6",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          },
          {
            "name": "write-large-file-warm/close",
            "value": 67.2,
            "range": "p90 +1.0",
            "unit": "ms",
            "extra": "3 runs, kept cache"
          }
        ]
      }
    ]
  }
}