---
layout: ../../layouts/Docs.astro
title: Schedule of Classes
description: Public terms, schools, programs, general education categories, course sections, and search from classes.usc.edu.
---

Reads the public Schedule of Classes (`classes.usc.edu`). Does not require sign-in. Returns terms, schools and programs, general education requirements and categories, course details, sections, seats, meeting times, instructors, and syllabus links. Building and room locations are not published by `classes.usc.edu`; use `usc webreg` for locations.

`TERM_CODE` is the year followed by one digit: `1` for spring, `2` for summer, or `3` for fall.

## Commands

| Command | Output |
| --- | --- |
| `usc classes terms` | Published terms, newest first |
| `usc classes schools TERM_CODE` | Schools and their program prefixes for a term |
| `usc classes program TERM_CODE SCHOOL_PREFIX PROGRAM_PREFIX` | Every course and section a program offers |
| `usc classes general-education TERM_CODE` | General education requirements and categories for a term |
| `usc classes general-education-category TERM_CODE REQUIREMENT_PREFIX CATEGORY_PREFIX` | Every course and section in a general education category |
| `usc classes course TERM_CODE COURSE_CODE` | One course and all of its sections |
| `usc classes search TERM_CODE TEXT` | Courses matching a code, title, description, or instructor |

## Examples

```sh
usc classes terms
usc classes schools 20271
usc classes program 20271 ENGV CSCI
usc classes general-education 20271
usc classes general-education-category 20271 ACORELIT ARTS
usc classes course 20271 CSCI-102
usc classes search 20271 "algorithms"
```
