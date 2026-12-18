### SonarQube

Static code analyser that scans code for security and maintainability issues.

https://sonarcloud.io/organizations/jacobmagnusbardie/

*After you have setup (a) code quality tool(s) and gone through the issues, your group should create a brief document that answers the following questions:*

## Found issues

State of the `dev` analysis on 2026-12-16: 4 open, 4 closed.

- login.html -> logins have no id or '<label>' (2 findings)
- integration_test.go -> complexity 17 (limit 15) "complexity is measured by counting execution paths & how hard code is to read". It was 21 when we first went through the findings.
- main.go -> "layout.html" repeated 4 times
- main.go -> "Content-Type" repeated 14 times
- main.go -> "application/json" repeated 9 times
- main_test.go -> complexity 16 (limit 15)
- style.css -> footer text contrast too low

Do you agree with the findings?

- Which ones did you fix?

-> login.html

-> main.go ("layout.html"): `main.go` now has the constant `layoutHTML`, added in #138

-> style.css: the grey text was made darker in #181

- Which ones did you ignore?

-> main_test.go

-> integration_test.go

-> main.go ("Content-Type", "application/json")

- Why?

Why was it not corrected

-> main_test.go becuase complexity overstepped by 1 (16/15) is not an issue for a project of our respective size. Also even if larger project one could argue allowing overstepping by 1, as these complexities are guidelines/agreed conventions and 16 rather than 15 barely makes a difference, practically. 

-> integration_test.go because it is test code, not production code, and it walks through the whole auth flow step by step, so it is long by nature. Complexity 17 (limit 15) is not great, but splitting it up would mean repeating the same setup in several tests, which is not worth it for a project of our size. Not urgent, because it does not affect users or how the app behaves, only how easy the test is to read.

-> main.go ("Content-Type", "application/json") because the repeated literals are all in one file and easy to read. Repeated 14 and 9 times, they are guidelines/agreed conventions rather than a bug. Constants would be a nice cleanup, but not important right now, and could be done if the file grows.

Why was it corrected

login.html because lack of id's or label means a screenreader cannot identify it. (no compatibility for people who cannot read)

main.go ("layout.html") because the template path is now one constant, so it is written in one place.

style.css because #181 made the grey text readable on the page background.