# T147 decisions (LAUN-325, LAUN-404): tokens only, capacity unit

Two owner decisions (2026-12-08). Nothing is built; the rules below stay as they are.

1. **No OAuth apps (LAUN-325).** Personal tokens and agent tokens are enough for a self-hosted install. There is no
   OAuth 2.0 app registration, no scopes grant screen and no admin approval of third-party apps. Revisit only if a
   hosted integration needs it (LAUN-312, LAUN-318); that needs a new decision record.
2. **Capacity stays data-driven (LAUN-404).** The capacity bar (T78) does not follow the team's `cycleMeasure`. It
   uses points when the cycle and its history have estimates, else issues, as T132 #5 says. Every number keeps its
   unit word. Reopen only with a new record that amends T132 #5.
