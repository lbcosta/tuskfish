Rules for every test, large or small:

- Test what a caller can see, through the interface that callers use. A test that breaks when the code is rearranged and the behavior stays the same is wrong. So is one that looks into the data file or the database when the interface can show the same thing.
- The expected value never comes from the calculation that the code does. Write it as a literal taken from the spec, from an example worked out by hand, or from the documentation. `want := a + b` for a function that adds can never fail, and neither can a constant compared with itself.
- Replace a dependency only at the edge of the system: another service, the clock, chance. Never replace a part of this project.
- A replacement does only what the real thing does. Take its behavior from a recorded answer, the documentation or the types of the dependency, and say in a comment where it came from.
- Use the words of `GLOSSARY.md` in names, and say in the name what happens, not how.
