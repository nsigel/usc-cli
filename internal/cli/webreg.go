package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"

	"github.com/nsigel/usc-cli/classes"
	"github.com/nsigel/usc-cli/webreg"
	"github.com/spf13/cobra"
)

func webregCommand() *cobra.Command {
	return group("webreg", "Plan and submit USC Web Registration changes",
		webregTermsCommand(), webregProgramsCommand(), webregCoursesCommand(),
		webregBinCommand(), webregCalendarCommand(),
		webregSectionCommand("add", "Add a section to myCourseBin", (*webreg.Client).Add),
		webregSectionCommand("schedule", "Schedule a course-bin section for registration at checkout", (*webreg.Client).Schedule),
		webregSectionCommand("unschedule", "Unschedule a section; a registered section is dropped at checkout", (*webreg.Client).Unschedule),
		webregSectionCommand("remove", "Remove an unscheduled, unregistered section from myCourseBin", (*webreg.Client).Remove),
		webregGradeOptionCommand(), webregCheckoutCommand(), webregSubmitCommand(),
	)
}

func addTermFlag(cmd *cobra.Command, term *string) {
	cmd.Flags().StringVar(term, "term", "", "five-digit term code from usc webreg terms, e.g. 20271")
	_ = cmd.MarkFlagRequired("term")
}

func webregTermsCommand() *cobra.Command {
	return &cobra.Command{
		Use: "terms", Short: "List registration terms", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := openWebReg(cmd)
			if err != nil {
				return err
			}
			defer client.Close()
			terms, err := client.Terms(cmd.Context())
			if err != nil {
				return err
			}
			return writeJSON(cmd, terms)
		},
	}
}

func webregProgramsCommand() *cobra.Command {
	var term string
	cmd := &cobra.Command{
		Use: "programs", Short: "List a term's schools and program codes", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := openWebReg(cmd)
			if err != nil {
				return err
			}
			defer client.Close()
			schools, err := client.Programs(cmd.Context(), term)
			if err != nil {
				return err
			}
			return writeJSON(cmd, schools)
		},
	}
	addTermFlag(cmd, &term)
	return cmd
}

func webregCoursesCommand() *cobra.Command {
	var term, programPrefix, courseCode string
	cmd := &cobra.Command{
		Use: "courses", Short: "List a program's courses or one course with sections", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var code classes.CourseCode
			if programPrefix == "" {
				var err error
				code, err = classes.ParseCourseCode(courseCode)
				if err != nil {
					return err
				}
			}
			client, err := openWebReg(cmd)
			if err != nil {
				return err
			}
			defer client.Close()
			if programPrefix != "" {
				courses, err := client.ProgramCourses(cmd.Context(), term, programPrefix)
				if err != nil {
					return err
				}
				return writeJSON(cmd, courses)
			}
			course, err := client.Course(cmd.Context(), term, code)
			if err != nil {
				return err
			}
			return writeJSON(cmd, course)
		},
	}
	addTermFlag(cmd, &term)
	cmd.Flags().StringVar(&programPrefix, "program", "", "program prefix, e.g. BUAD")
	cmd.Flags().StringVar(&courseCode, "course", "", "course code, e.g. BUAD-302")
	cmd.MarkFlagsOneRequired("program", "course")
	cmd.MarkFlagsMutuallyExclusive("program", "course")
	return cmd
}

func webregBinCommand() *cobra.Command {
	var term string
	cmd := &cobra.Command{
		Use: "bin", Short: "Show myCourseBin with schedule and registration state", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := openWebReg(cmd)
			if err != nil {
				return err
			}
			defer client.Close()
			bin, err := client.CourseBin(cmd.Context(), term)
			if err != nil {
				return err
			}
			return writeJSON(cmd, bin)
		},
	}
	addTermFlag(cmd, &term)
	return cmd
}

func webregCalendarCommand() *cobra.Command {
	var term string
	cmd := &cobra.Command{
		Use: "calendar", Short: "Show weekly meetings with scheduled, registered, and conflict status", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := openWebReg(cmd)
			if err != nil {
				return err
			}
			defer client.Close()
			events, err := client.Calendar(cmd.Context(), term)
			if err != nil {
				return err
			}
			return writeJSON(cmd, events)
		},
	}
	addTermFlag(cmd, &term)
	return cmd
}

func webregSectionCommand(use, short string, action func(*webreg.Client, context.Context, string, string) error) *cobra.Command {
	var term string
	cmd := &cobra.Command{
		Use: use + " SECTION_ID", Short: short, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sectionID, err := classes.ParseSectionID(args[0])
			if err != nil {
				return err
			}
			client, err := openWebReg(cmd)
			if err != nil {
				return err
			}
			defer client.Close()
			if err := action(client, cmd.Context(), term, sectionID); err != nil {
				return err
			}
			return writeJSON(cmd, map[string]bool{"ok": true})
		},
	}
	addTermFlag(cmd, &term)
	return cmd
}

func webregGradeOptionCommand() *cobra.Command {
	var term string
	cmd := &cobra.Command{
		Use: "grade-option SECTION_ID CODE", Short: "Change a course-bin section's grade option (codes from usc webreg bin)", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			sectionID, err := classes.ParseSectionID(args[0])
			if err != nil {
				return err
			}
			client, err := openWebReg(cmd)
			if err != nil {
				return err
			}
			defer client.Close()
			response, err := client.SetGradeOption(cmd.Context(), term, sectionID, args[1])
			if err != nil {
				return err
			}
			return writeJSON(cmd, map[string]string{"response": response})
		},
	}
	addTermFlag(cmd, &term)
	return cmd
}

func webregCheckoutCommand() *cobra.Command {
	var term string
	cmd := &cobra.Command{
		Use: "checkout", Short: "Preview pending registrations and drops without submitting", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := openWebReg(cmd)
			if err != nil {
				return err
			}
			defer client.Close()
			checkout, err := client.Checkout(cmd.Context(), term)
			if err != nil {
				return err
			}
			return writeJSON(cmd, checkout)
		},
	}
	addTermFlag(cmd, &term)
	return cmd
}

func webregSubmitCommand() *cobra.Command {
	var previewFile string
	var confirm bool
	cmd := &cobra.Command{
		Use: "submit", Short: "Submit checkout: register and drop the sections checkout lists", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !confirm {
				return errors.New("submit changes your enrollment; review usc webreg checkout, then pass --confirm")
			}
			data, err := os.ReadFile(previewFile)
			if err != nil {
				return err
			}
			var preview webreg.Checkout
			if err := json.Unmarshal(data, &preview); err != nil {
				return err
			}
			client, err := openWebReg(cmd)
			if err != nil {
				return err
			}
			defer client.Close()
			result, err := client.Submit(cmd.Context(), &preview)
			if err != nil {
				return err
			}
			return writeJSON(cmd, result)
		},
	}
	cmd.Flags().StringVar(&previewFile, "preview", "", "file holding the output of usc webreg checkout that you reviewed")
	_ = cmd.MarkFlagRequired("preview")
	cmd.Flags().BoolVar(&confirm, "confirm", false, "confirm the enrollment change shown by usc webreg checkout")
	return cmd
}
