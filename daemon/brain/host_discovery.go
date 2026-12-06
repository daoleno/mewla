package brain

import (
	"fmt"
	"strings"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/modelprofiles"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
	"github.com/google/uuid"
)

// hostDiscovery is the read-only decision produced before any route or
// Session mutation. Keeping it separate makes liveness uncertainty fail closed at one
// boundary and leaves ensureHostWorker responsible for applying the decision.
type hostDiscovery struct {
	hostSession   HostSession
	command       string
	id            string
	reuse         *classifier.Worker
	bootstrap     bool
	replaceReason string
	replaceDetail string
	resumeToken   string
}

type hostLaunchPreparation struct {
	command            string
	env                map[string]string
	provisionalID      string
	resumeBindingFound bool
}

// resolveHostResume picks the native resume command for a Host whose Session is
// gone, before route or Session mutation. A conversation Mewla cannot resume
// (none recorded, or one its agent cannot resume) is not a reason to leave
// Brain without a Host: the Brain starts fresh with its workspace handoff and
// Chat says the earlier conversation was not resumed.
func (s *Service) resolveHostResume(executor work.WorkerExecutor, discovery hostDiscovery) (hostDiscovery, error) {
	hostSession, id := discovery.hostSession, discovery.id
	command, replaceReason, replaceDetail := discovery.command, discovery.replaceReason, discovery.replaceDetail
	resumeToken := ""
	if replaceReason == hostReplaceReasonSessionMissing {
		token, known, resumable := s.hostProviderResumeToken(hostSession, executor)
		switch {
		case known && !resumable:
			s.recordHostReplacement(HostReplacementEvent{
				Reason:           hostReplaceReasonSessionMissingUnrecoverable,
				FromID:           id,
				FromExecutorID:   hostSession.ExecutorID,
				ResolvedExecutor: executor.ID,
				Detail: fmt.Sprintf(
					"has_session=false id=%q provider_session=%q executor=%q: no native resume shape; starting fresh",
					id, token, executor.ID,
				),
			})
		case known:
			resumeCommand, err := s.hostLaunchCommand(executor, token)
			if err != nil {
				s.recordHostReplacement(HostReplacementEvent{
					Reason:           hostReplaceReasonSessionMissingUnrecoverable,
					FromID:           id,
					FromExecutorID:   hostSession.ExecutorID,
					ResolvedExecutor: executor.ID,
					Detail: fmt.Sprintf(
						"has_session=false id=%q provider_session=%q: %v; starting fresh",
						id, token, err,
					),
				})
				break
			}
			command = resumeCommand
			resumeToken = token
			replaceDetail = fmt.Sprintf("has_session=false id=%q provider_session_id=%q", id, token)
		}
	}

	discovery.command, discovery.resumeToken, discovery.replaceDetail = command, resumeToken, replaceDetail
	return discovery, nil
}

func (s *Service) prepareHostLaunch(executor work.WorkerExecutor, id, command, resumeToken string) (hostLaunchPreparation, error) {
	p := hostLaunchPreparation{command: command, env: brainSessionEnvironment()}
	// Allocate identity only for an actual fresh launch, not each discovery poll.
	if resumeToken == "" && work.InferWorkerProvider(command, executor.Provider) == work.WorkerProviderClaude {
		_, present, err := work.ProviderResumeToken(work.WorkerProviderClaude, command)
		if err != nil {
			return p, err
		}
		if !present {
			p.command, err = work.WithClaudeSessionID(command, uuid.NewString())
			if err != nil {
				return p, err
			}
		}
	}
	routes := s.sessionRoutes()
	if routes != nil && strings.TrimSpace(id) != "" && resumeToken != "" {
		routeCommand, routeEnv, found, err := routes.ResumeLaunch(id, command)
		if err != nil {
			return p, fmt.Errorf("brain host refusing blank replacement: recorded route for session %q cannot be resumed: %w", id, err)
		}
		p.resumeBindingFound = found
		if found {
			if strings.TrimSpace(routeCommand) != "" {
				p.command = routeCommand
			}
			p.env = mergeStringMaps(p.env, routeEnv)
		}
	}
	if routes == nil || p.resumeBindingFound {
		return p, nil
	}
	clientHint := work.ProfileClientExecutor(executor.Provider, executor.Command, executor.ID)
	plan, planErr := routes.PrepareLaunch(clientHint, "", p.command)
	if planErr != nil && !plan.Persist.Applied && !plan.Bypass {
		return p, fmt.Errorf("brain host profile prepare: %w", planErr)
	}
	if plan.Applied && !plan.Bypass {
		if strings.TrimSpace(plan.Command) != "" {
			p.command = plan.Command
		}
		p.env = mergeStringMaps(p.env, plan.Env)
		p.provisionalID = plan.ProvisionalID
		if planErr != nil || !plan.Persist.Durable {
			if planErr == nil {
				planErr = modelprofiles.ErrPersistDirSync
			}
			logger.Warn("host profile prepare applied but not known to be durable; commit is the durability barrier", applog.Err(planErr))
		}
	}
	return p, nil
}

func (s *Service) discoverHostWorker(executor work.WorkerExecutor) (hostDiscovery, error) {
	if s == nil || s.store == nil || s.watcher == nil {
		return hostDiscovery{}, nil
	}
	hostSession, err := s.store.HostSession()
	if err != nil {
		return hostDiscovery{}, err
	}
	command, err := s.hostCommand(executor)
	if err != nil {
		return hostDiscovery{}, err
	}
	d := hostDiscovery{hostSession: hostSession, command: command, id: strings.TrimSpace(hostSession.ID)}
	if d.id == "" {
		recovered, err := s.recoverMatchingHost(executor, hostSession)
		if err != nil {
			return hostDiscovery{}, err
		}
		if recovered != nil {
			if err := s.rebindRecoveredHost("", recovered, executor, hostSession); err != nil {
				return hostDiscovery{}, err
			}
			if err := s.ensureHostActivation(recovered.ID, recovered.Command, executor, false, false); err != nil {
				return hostDiscovery{}, err
			}
			_, _ = s.BindHostProviderTranscript()
			d.id, d.command, d.reuse = recovered.ID, recovered.Command, recovered
			return d, nil
		}
		d.replaceReason = hostReplaceReasonNoRecordedHost
		return d, nil
	}
	presence, probeErr := s.watcher.ProbeSession(d.id)
	if probeErr == nil && presence == watcher.SessionPresencePresent && s.hostSessionExited(d.id) {
		// The session host keeps a Session whose program ended. The Brain is
		// gone: close the ended Session and start the Brain again in its conversation.
		// A program that ended at start is the problem to show, with how it
		// ended: the same launch would end the same way.
		_ = s.hostExitedAtStart(d.id, command, executor)
		if err := s.watcher.KillSession(d.id); err != nil {
			return hostDiscovery{}, fmt.Errorf("close the ended Brain Session %s: %w", d.id, err)
		}
		presence = watcher.SessionPresenceAbsent
	}
	if probeErr == nil && presence == watcher.SessionPresenceAbsent {
		// A cleanup probe may map a lost socket to absence. Replacement requires
		// a second, successful inventory on the watcher's explicitly selected server.
		absent, err := s.watcher.ResolveDelegatedAbsence(d.id)
		if err != nil {
			return hostDiscovery{}, fmt.Errorf("brain host recorded session liveness unknown: %w", err)
		}
		if !absent {
			presence = watcher.SessionPresencePresent
		}
	}
	switch {
	case probeErr != nil || presence == watcher.SessionPresenceUnknown:
		if probeErr == nil {
			probeErr = fmt.Errorf("Session probe returned unknown for %q", d.id)
		}
		return hostDiscovery{}, fmt.Errorf("brain host recorded session liveness unknown: %w", probeErr)
	case presence == watcher.SessionPresencePresent:
		if worker := s.watcher.GetWorker(d.id); worker != nil {
			if s.hostWorkerMatches(worker, executor) {
				if strings.TrimSpace(hostSession.ExecutorID) != executor.ID {
					if err := s.store.SetHostSession(d.id, executor.ID); err != nil {
						return hostDiscovery{}, err
					}
				}
				if err := s.ensureHostActivation(d.id, command, executor, false, false); err != nil {
					return hostDiscovery{}, err
				}
				_, _ = s.BindHostProviderTranscript()
				return hostDiscovery{hostSession: hostSession, command: command, id: d.id, reuse: worker}, nil
			}
			d.replaceReason = hostReplaceReasonProviderMismatch
			d.replaceDetail = fmt.Sprintf("recorded_executor=%q resolved_executor=%q worker_command=%q worker_provider=%q", hostSession.ExecutorID, executor.ID, strings.TrimSpace(worker.Command), work.InferWorkerProvider(worker.Command))
			s.recordHostReplacement(HostReplacementEvent{Reason: d.replaceReason, FromID: d.id, FromExecutorID: hostSession.ExecutorID, FromCommand: worker.Command, ResolvedExecutor: executor.ID, Detail: d.replaceDetail})
			if err := s.teardownHostSession(d.id); err != nil {
				return hostDiscovery{}, fmt.Errorf("brain host provider replacement teardown: %w", err)
			}
		} else {
			if strings.TrimSpace(hostSession.ExecutorID) != executor.ID {
				if err := s.store.SetHostSession(d.id, executor.ID); err != nil {
					return hostDiscovery{}, err
				}
			}
			return hostDiscovery{hostSession: hostSession, command: command, id: d.id, bootstrap: true}, nil
		}
	default:
		recovered, recoverErr := s.recoverMatchingHost(executor, hostSession)
		if recoverErr != nil {
			return hostDiscovery{}, recoverErr
		}
		if recovered != nil {
			if err := s.rebindRecoveredHost(d.id, recovered, executor, hostSession); err != nil {
				return hostDiscovery{}, err
			}
			if err := s.ensureHostActivation(recovered.ID, recovered.Command, executor, false, false); err != nil {
				return hostDiscovery{}, err
			}
			return hostDiscovery{hostSession: hostSession, command: recovered.Command, id: recovered.ID, reuse: recovered}, nil
		}
		d.replaceReason = hostReplaceReasonSessionMissing
		d.replaceDetail = fmt.Sprintf("probe=absent id=%q", d.id)
		s.recordHostReplacement(HostReplacementEvent{Reason: d.replaceReason, FromID: d.id, FromExecutorID: hostSession.ExecutorID, ResolvedExecutor: executor.ID, Detail: d.replaceDetail})
	}
	return d, nil
}

func hostBootstrapRef(s *Service, d hostDiscovery) WorkerRef {
	return WorkerRef{ID: d.id, Name: "Brain", Status: string(classifier.StateUnknown), Summary: "Session observation pending", Cwd: s.brainWorkspace(), Command: d.command, Updated: d.hostSession.UpdatedAt, Hidden: true}
}
