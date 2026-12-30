// Package agentmodules is the one Register call for every JobShout specialist.
//
// All specialists are wired this way: own package, then register here.
// A new agent does not need significant platform changes — register it, do not
// add a switch. See .claude/rules/agent-modules.md.
package agentmodules

import (
	"context"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/abtest"
	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/blog"
	"github.com/jobshout/server/internal/career"
	"github.com/jobshout/server/internal/companyweb"
	"github.com/jobshout/server/internal/course"
	"github.com/jobshout/server/internal/creditcontroller"
	"github.com/jobshout/server/internal/facebook"
	"github.com/jobshout/server/internal/freelancerassist"
	"github.com/jobshout/server/internal/gpuprice"
	"github.com/jobshout/server/internal/hiringassist"
	"github.com/jobshout/server/internal/images"
	"github.com/jobshout/server/internal/jobshoutcomwriter"
	"github.com/jobshout/server/internal/linkedin"
	"github.com/jobshout/server/internal/linuxpatch"
	"github.com/jobshout/server/internal/mail"
	"github.com/jobshout/server/internal/marketingemail"
	"github.com/jobshout/server/internal/marketingmanager"
	"github.com/jobshout/server/internal/metalead"
	"github.com/jobshout/server/internal/pentester"
	"github.com/jobshout/server/internal/projectbreakdown"
	"github.com/jobshout/server/internal/proposalgen"
	"github.com/jobshout/server/internal/prreview"
	"github.com/jobshout/server/internal/receptionist"
	"github.com/jobshout/server/internal/research"
	"github.com/jobshout/server/internal/secretsrot"
	"github.com/jobshout/server/internal/seo"
	"github.com/jobshout/server/internal/service"
	"github.com/jobshout/server/internal/simpro"
	"github.com/jobshout/server/internal/interviewprep"
	"github.com/jobshout/server/internal/skillgap"
	"github.com/jobshout/server/internal/talentmatch"
	"github.com/jobshout/server/internal/teambuilder"
	"github.com/jobshout/server/internal/video"
	"github.com/jobshout/server/internal/waflab"
)

// Deps is the launch surface each specialist needs. Nil fields mean that
// agent's Launch returns "not configured". Extra chat tools attach via
// agentmodule.SetToolInstaller in the tools package, not from here.
type Deps struct {
	Career           service.CareerService
	Research         service.ResearchService
	Blog             service.BlogService
	Mail             service.MailService
	Pentest          service.PentestService
	Reviews          service.ReviewService
	Images           *service.ImageService
	CreditController *creditcontroller.Client
	Simpro           *simpro.Client
	WAFLab           waflab.Runner
	ABTest           *abtest.Client
	SEO              seo.Runner
	SecretsRotation  secretsrot.Runner
	LinuxPatch       linuxpatch.Runner
	Course           course.Runner
	LinkedIn         linkedin.Runner
	Facebook         facebook.Runner
	CompanyWeb       companyweb.Runner
	Video            video.Runner
	MarketingEmail   marketingemail.Runner
	Marketing        *marketingmanager.Service
	MetaLead         metalead.Runner
	Receptionist     receptionist.Runner
	GPUPrice         gpuprice.Runner
	ProposalGen      proposalgen.Runner
	ProjectBreakdown projectbreakdown.Runner
	TalentMatch      talentmatch.Runner
	FreelancerAssist freelancerassist.Runner
	HiringAssist     hiringassist.Runner
	TeamBuilder      teambuilder.Runner
	SkillGap         skillgap.Runner
	InterviewPrep    interviewprep.Runner
}

func init() {
	// Schemas must exist for tests that never call Register with real services.
	// Production upserts Launch via Register from main.
	Register(Deps{})
}

// Register adds every builtin specialist.
//
// All specialists are wired this way: own package, then one Register call.
// A new agent does not need significant platform changes — register it, do not
// add a switch. Extra chat tools attach via SetToolInstaller; NewRegistryWithTools
// iterates the registry rather than naming agents.
func Register(d Deps) {
	// Rail order matches the previous Task Manager BUILTINS list.
	agentmodule.Register(pentester.Module(d.Pentest))
	agentmodule.Register(prreview.Module(d.Reviews))
	agentmodule.Register(mail.Module(d.Mail))
	agentmodule.Register(career.Module(d.Career))
	agentmodule.Register(blog.Module(d.Blog))
	agentmodule.Register(jobshoutcomwriter.Module(d.Blog))
	agentmodule.Register(images.Module(imageAdapter{d.Images}))
	agentmodule.Register(research.Module(d.Research))
	agentmodule.Register(creditcontroller.Module(d.CreditController))
	agentmodule.Register(simpro.Module(d.Simpro))
	agentmodule.Register(waflab.Module(d.WAFLab))
	agentmodule.Register(abtest.Module(d.ABTest))
	agentmodule.Register(seo.Module(d.SEO))
	agentmodule.Register(secretsrot.Module(d.SecretsRotation))
	agentmodule.Register(linuxpatch.Module(d.LinuxPatch))
	agentmodule.Register(course.Module(d.Course))
	agentmodule.Register(linkedin.Module(d.LinkedIn))
	agentmodule.Register(facebook.Module(d.Facebook))
	agentmodule.Register(companyweb.Module(d.CompanyWeb))
	agentmodule.Register(video.Module(d.Video))
	agentmodule.Register(marketingemail.Module(d.MarketingEmail))
	agentmodule.Register(marketingmanager.Module(d.Marketing))
	agentmodule.Register(metalead.Module(d.MetaLead))
	agentmodule.Register(receptionist.Module(d.Receptionist))
	agentmodule.Register(gpuprice.Module(d.GPUPrice))
	agentmodule.Register(proposalgen.Module(d.ProposalGen))
	agentmodule.Register(projectbreakdown.Module(d.ProjectBreakdown))
	agentmodule.Register(talentmatch.Module(d.TalentMatch))
	agentmodule.Register(freelancerassist.Module(d.FreelancerAssist))
	agentmodule.Register(hiringassist.Module(d.HiringAssist))
	agentmodule.Register(teambuilder.Module(d.TeamBuilder))
	agentmodule.Register(skillgap.Module(d.SkillGap))
	agentmodule.Register(interviewprep.Module(d.InterviewPrep))
}

type imageAdapter struct{ svc *service.ImageService }

func (a imageAdapter) Enabled() bool {
	return a.svc != nil && a.svc.Enabled()
}

func (a imageAdapter) Generate(ctx context.Context, orgID, userID uuid.UUID, prompt, source string) (string, *uuid.UUID, error) {
	if a.svc == nil {
		return "", nil, nil
	}
	res, err := a.svc.Generate(ctx, service.GenerateImageRequest{
		OrgID:  orgID,
		UserID: &userID,
		Prompt: prompt,
		Source: source,
	})
	if err != nil {
		return "", nil, err
	}
	return res.URL, res.RecordID, nil
}
