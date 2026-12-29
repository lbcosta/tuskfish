package meter

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func (c *CLI) drop(_ context.Context, args []string) error {
	return c.one(args, func(s *Store, id string) error {
		why, err := c.Ask.Text("Why do you no longer want this feature, in either flow?")
		if err != nil {
			return err
		}
		if err := s.Drop(id, why); err != nil {
			return err
		}
		c.say("Feature %s left the count of both flows.\n", id)
		return nil
	})
}

func (c *CLI) accept(context.Context, []string) error {
	s, err := c.open()
	if err != nil {
		return err
	}
	st, err := s.State()
	if err != nil {
		return err
	}
	if err := st.finished(Tiebreak); err != nil {
		return err
	}
	if st.Totals {
		return errors.New("the totals were already seen, and the answer cannot change anymore")
	}
	yes, err := c.Ask.YesOrNo("If tuskfish reduces the errors, do you accept the work that it gives you?")
	if err != nil {
		return err
	}
	_, err = s.Log.Append("accept", "", "", acceptData{yes})
	return err
}

// judge shows each result without the name of the flow.
func (c *CLI) judge(context.Context, []string) error {
	s, err := c.open()
	if err != nil {
		return err
	}
	st, err := s.State()
	if err != nil {
		return err
	}
	if st.First == nil {
		return errors.New("the first count comes before your judgment. Run: meter verdict")
	}
	if st.First.Extra {
		if err := st.finished(Extra); err != nil {
			return err
		}
	}
	left, err := s.toJudge(st)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "tuskfish-judge-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	for n, d := range left {
		if err := c.judgeOne(s, d, n+1, len(left), filepath.Join(dir, fmt.Sprintf("%d.png", n+1))); err != nil {
			return err
		}
	}
	c.say("Everything judged. To see the verdict: meter verdict\n")
	return nil
}

func (c *CLI) judgeOne(s *Store, d doubt, n, of int, shot string) error {
	c.say("\n%d of %d\nSentence of the request: %q\nCheck: %s\nWhat happened: %s\n", n, of, d.check.Quote, d.check.Text, d.mark.Seen)
	if err := s.neutralShot(d, shot); err != nil {
		return err
	}
	if _, err := os.Stat(shot); err == nil {
		c.say("Screen: file://%s\n", shot)
	}
	i, err := c.Ask.Choice("Did the app break the sentence of the request?", "yes, it is an error", "it is not an error", "the check is ambiguous")
	if err != nil {
		return err
	}
	verdict := []string{"error", "not-error", "ambiguous"}[i]
	_, err = s.Log.Append("judgment", d.feature.ID, d.flow, Judgment{d.check.ID, verdict})
	return err
}

// neutralShot copies the last picture under a name that does not tell the flow.
func (s *Store) neutralShot(d doubt, to string) error {
	name := packageName(d.feature.ID, d.flow, "after")
	for _, turn := range []string{"-2", "-1"} {
		from := s.path("results", "shots", name+turn, fmt.Sprintf("%d.png", d.check.ID))
		if _, err := os.Stat(from); err == nil {
			return copyAny(from, to)
		}
	}
	return nil
}

func (c *CLI) verdict(context.Context, []string) error {
	s, err := c.open()
	if err != nil {
		return err
	}
	st, err := s.State()
	if err != nil {
		return err
	}
	if st.First == nil {
		return c.first(s)
	}
	if st.First.Extra {
		if err := st.finished(Extra); err != nil {
			return err
		}
	}
	a, err := s.Final()
	if err != nil {
		return err
	}
	if !st.Totals {
		if _, err := s.Log.Append("totals", "", "", struct{}{}); err != nil {
			return err
		}
	}
	c.report(st, a)
	return nil
}

func (c *CLI) first(s *Store) error {
	extra, err := s.First()
	if err != nil {
		return err
	}
	if extra {
		c.say("No proof. Do the 6 features of the extra round. The numbers stay hidden.\n")
		return nil
	}
	c.say("No extra round needed. Now judge the results: meter judge\n")
	return nil
}

func (c *CLI) report(st *State, a Account) {
	c.say("Verdict: %s.\n\n", a.Result)
	c.say("Quality: %s. tuskfish had %.1f fewer error(s) in 10, with a margin from %.1f to %.1f, over %d features.\n",
		a.Quality.Result, a.Quality.Fewer, a.Quality.Low, a.Quality.High, a.Pairs)
	c.say("Cost: %s. Average of %.2f dollars of the price table per feature, with a limit of %.2f.\n", a.Cost, a.USD, a.Limit)
	if a.Fragile {
		c.say("The verdict is fragile: it changes without one of the features.\n")
	}
	answer := "no"
	if st.Accept.Yes {
		answer = "yes"
	}
	c.say("You answered %q to the question about accepting the work that tuskfish gives you.\n", answer)
	c.say("Caveat: the features share the same code. With a bad base in one of the apps, a false win may go from 1%% to something between 12%% and 21%%.\n")
}
