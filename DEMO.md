# Demo script

The video is a screen recording of the running app with captions and no narration. It runs for about 2:40 and shows the five capabilities in this order. Both roadmaps in it come from live Claude requests; nothing is mocked.

| Time | Capability | What happens on screen |
|---|---|---|
| 0:00 | | Create a profile, "Alex" |
| 0:05 | Skill profile | Save a background note. Add Swift (Expert, 8 years, not in the skill graph so labelled User-added), iOS, SQL and Git with levels |
| 0:20 | Skill profile, agent feature | Goal of kind role: "Become a Go backend developer or a DevOps engineer". The planner asks which of the two is meant instead of guessing |
| 0:30 | Agent feature | Pick "Go backend developer". One Claude request returns the roadmap as structured JSON, which Go validates as a whole |
| 0:55 | Gap analysis | The draft: current level and needed level per skill, starting from the skill graph, with AI-suggested skills labelled. Open a step to see its milestones and activities. Remove a step, change a target, accept |
| 1:15 | Learning path | The roadmap: ordered steps, the current one open with its milestones, how to tell the next level is reached, and what to build, practise and read |
| 1:20 | Progress check | "I've reached Novice", then "I've reached Working": the profile level rises, the next milestone opens, the counts update |
| 1:30 | Progress check | Change the goal to "Go backend developer who also deploys and runs services on Kubernetes". The new draft is compared with the current roadmap (New, Kept, changed targets, dropped). Accept: the levels already reached still count |
| 2:10 | Agent feature, LLM failure | The server is restarted with the Claude API unreachable. A new goal fails after one automatic retry: "The AI planner didn't answer", with Try again and Plan it myself. The roadmap is untouched |
| 2:25 | Agent feature, LLM failure | Plan it myself: the same review screen, empty. Add REST API at Proficient and write when it is done. Discard, and the roadmap is as it was |

## Recording it again

The recording is driven through the Chrome DevTools protocol against a fresh database, so it can be repeated. The steps by hand:

1. `go run . -db demo.db` with `ANTHROPIC_API_KEY` set, and follow the table up to 2:10.
2. Stop the server and start it again with `ANTHROPIC_API_KEY=placeholder ANTHROPIC_BASE_URL=http://127.0.0.1:1 go run . -db demo.db`.
3. Follow the last two rows.
