package pairing

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-terminal/internal/motion"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/internal/theme"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// Modal renders the centered Desktop QR Pairing & Paired Devices modal overlay.
type Modal struct {
	Store *state.Store
}

// Render implements core.Node.
func (m Modal) Render(cx *core.Scope) core.Node {
	store := m.Store
	return core.Presence{
		When: store.PairModalOpen.Get,
		Then: func(cx *core.Scope) core.Node {
			return m.renderOpen(cx)
		},
	}
}

func (m Modal) renderOpen(cx *core.Scope) core.Node {
	store := m.Store

	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, func() {
		store.ClosePairModal()
	})

	scrimMotion := core.NewMotion(cx, &motion.ScrimEnter)
	scrimMotion.Exit(motion.ScrimExit)
	cardMotion := core.NewMotion(cx, &motion.ModalEnter)
	cardMotion.Exit(motion.ModalExit)

	return core.View{
		TestID: "pair-overlay",
		Style: core.Style{
			Position:       core.Absolute,
			Left:           core.Pt(0),
			Top:            core.Pt(0),
			Right:          core.Pt(0),
			Bottom:         core.Pt(0),
			ZIndex:         100,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Padding:        core.All(20),
		},
		Children: []core.Node{
			// Frosted animated scrim
			core.View{
				OnPress: func(core.PressEvent) { store.ClosePairModal() },
				StyleFunc: func() core.Style {
					return core.Style{
						Position:        core.Absolute,
						Left:            core.Pt(0),
						Top:             core.Pt(0),
						Right:           core.Pt(0),
						Bottom:          core.Pt(0),
						Background:      store.Palette().ModalScrim,
						BackdropFilters: []core.Filter{core.Blur(8)},
						Animated:        scrimMotion.Style(),
					}
				},
			},
			// Frosted glass modal card
			core.View{
				TestID: "pair-modal",
				StyleFunc: func() core.Style {
					p := store.Palette()
					s := core.Style{
						Width:           core.Pct(100),
						MaxWidth:        core.Pt(420),
						MaxHeight:       core.Pt(620),
						CornerRadius:    14,
						BorderCurve:     core.BorderCurveContinuous,
						Overflow:        core.Hidden,
						Background:      p.GlassBG,
						BackdropFilters: []core.Filter{core.Blur(32)},
						BorderWidth:     1,
						BorderColor:     p.Border,
						Shadows:         motion.ModalShadows(p.Dark),
						Animated:        cardMotion.Style(),
					}
					if !p.Dark {
						s.GlassEffect = core.GlassRegular
					}
					return s
				},
				Children: []core.Node{
					// Header
					core.View{
						StyleFunc: func() core.Style {
							p := store.Palette()
							return core.Style{
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifySpaceBetween,
								Height:         core.Pt(46),
								Padding:        core.Symmetric(0, 16),
								Borders:        core.Edges{Bottom: 1},
								BorderColors:   core.EdgeColors{Bottom: p.Hairline},
								FlexShrink:     core.NoShrink,
							}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
								Children: []core.Node{
									theme.Icon(lucide.Smartphone, 15, func() core.Color { return store.Palette().Accent }),
									theme.Textf(func() string { return store.Strings().PairMobileDevice }, 14, ui.Semibold, func() core.Color { return store.Palette().Text }),
								},
							},
							core.View{
								TestID: "pair-modal-close",
								Label:  store.Strings().Close,
								OnPress: func(core.PressEvent) {
									store.ClosePairModal()
								},
								StyleFunc: func() core.Style {
									p := store.Palette()
									return core.Style{
										Width:          core.Pt(26),
										Height:         core.Pt(26),
										CornerRadius:   6,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										Cursor:         core.CursorPointer,
										Hover:          &core.Style{Background: p.HoverBG},
									}
								},
								Children: []core.Node{
									theme.Icon(lucide.X, 14, func() core.Color { return store.Palette().TextMuted }),
								},
							},
						},
					},
					// Body
					core.Scroll{
						Style: core.Style{
							FlexGrow:   1,
							FlexShrink: core.Shrink(1),
							MinHeight:  core.Pt(0),
							Padding:    core.All(18),
						},
						Children: []core.Node{
							core.Dynamic(func(cx *core.Scope) core.Node {
								status := store.PairingStatus.Get()
								errMsg := store.PairingError.Get()
								p := store.Palette()
								tr := store.Strings()

								var sections []core.Node

								switch {
								case status != nil && status.Pending != nil:
									sections = append(sections, m.renderPendingCard(status.Pending, p))
								case status != nil && status.Session != nil:
									sections = append(sections, m.renderQRSession(cx, status.Session, p))
								default:
									msg := errMsg
									if msg == "" {
										msg = tr.PairingExpired
									}
									sections = append(sections, core.View{
										Style: core.Style{
											Padding:      core.All(16),
											CornerRadius: 10,
											Background:   p.SurfaceBG,
											BorderWidth:  1,
											BorderColor:  p.Hairline,
											AlignItems:   core.AlignCenter,
											Gap:          12,
										},
										Children: []core.Node{
											theme.Icon(lucide.QrCode, 28, theme.Fixed(p.TextFaint)),
											core.Text{
												Content: msg,
												Style:   core.Style{FontSize: 12, Color: p.TextMuted, TextAlign: core.TextAlignCenter},
											},
											ui.Button{
												TestID:  "pair-regenerate",
												Text:    tr.RegenerateQR,
												Icon:    lucide.RefreshCw,
												Variant: ui.ButtonPrimary,
												OnPress: func() { store.OpenPairingSession() },
											},
										},
									})
								}

								if errMsg != "" && status != nil && (status.Session != nil || status.Pending != nil) {
									sections = append(sections, core.View{
										Style: core.Style{
											Padding:      core.Symmetric(8, 10),
											CornerRadius: 8,
											Background:   theme.WithAlpha(p.StatusError, 0.14),
											BorderWidth:  1,
											BorderColor:  theme.WithAlpha(p.StatusError, 0.35),
										},
										Children: []core.Node{
											core.Text{
												Content: errMsg,
												Style:   core.Style{FontSize: 11, Color: p.StatusError},
											},
										},
									})
								}

								// Paired Devices list section
								sections = append(sections, m.renderPairedDevices(status, p))

								return core.View{
									Style:    core.Style{Gap: 16},
									Children: sections,
								}
							}),
						},
					},
				},
			},
		},
	}
}

func (m Modal) renderPendingCard(req *protocol.PendingPairRequest, p theme.ChromePalette) core.Node {
	store := m.Store
	tr := store.Strings()
	meta := req.Platform
	if req.RemoteAddr != "" {
		if meta != "" {
			meta += " · " + req.RemoteAddr
		} else {
			meta = req.RemoteAddr
		}
	}

	return core.View{
		// A new request replaces the pending one: its card is another view, so the focus on Approve or Reject does not pass to it.
		TestID: "pair-pending-card-" + req.RequestID,
		Style: core.Style{
			Padding:      core.All(18),
			CornerRadius: 10,
			Background:   p.SurfaceBG,
			BorderWidth:  1,
			BorderColor:  p.Accent,
			AlignItems:   core.AlignCenter,
			Gap:          12,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Width:          core.Pt(40),
					Height:         core.Pt(40),
					CornerRadius:   20,
					Background:     p.AccentSoft,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				},
				Children: []core.Node{
					theme.Icon(lucide.ShieldCheck, 20, theme.Fixed(p.Accent)),
				},
			},
			core.Text{
				Content: tr.PairRequestFrom,
				Style:   core.Style{FontSize: 11, FontWeight: ui.Medium, Color: p.TextMuted},
			},
			core.View{
				Style: core.Style{AlignItems: core.AlignCenter, Gap: 2},
				Children: []core.Node{
					core.Text{
						Content: req.DeviceName,
						Style:   core.Style{FontSize: 16, FontWeight: ui.Semibold, Color: p.Text},
					},
					core.Show{
						When: func() bool { return meta != "" },
						Then: func(*core.Scope) core.Node {
							return core.Text{
								Content: meta,
								Style:   core.Style{FontSize: 11, Color: p.TextFaint},
							}
						},
					},
				},
			},
			// Verification code display
			core.View{
				Style: core.Style{
					Padding:      core.Symmetric(10, 20),
					CornerRadius: 8,
					Background:   p.InputBG,
					BorderWidth:  1,
					BorderColor:  p.Border,
					AlignItems:   core.AlignCenter,
					Gap:          2,
				},
				Children: []core.Node{
					core.Text{
						Content: tr.VerificationCode,
						Style:   core.Style{FontSize: 10, Color: p.TextFaint},
					},
					core.Text{
						TestID:  "pair-pending-code",
						Content: req.Code,
						Style: core.Style{
							FontSize:      26,
							FontWeight:    ui.Bold,
							FontFamily:    ui.Mono,
							LetterSpacing: 3,
							Color:         p.Accent,
						},
					},
				},
			},
			// Approve / Reject buttons
			core.View{
				Style: core.Style{Direction: core.Row, Gap: 10, Margin: core.Edges{Top: 4}},
				Children: []core.Node{
					ui.Button{
						TestID:  "pair-reject",
						Text:    tr.Reject,
						Icon:    lucide.X,
						Variant: ui.ButtonDanger,
						OnPress: func() {
							store.RejectPairing(req.RequestID)
						},
					},
					ui.Button{
						TestID:  "pair-approve",
						Text:    tr.Approve,
						Icon:    lucide.Check,
						Variant: ui.ButtonPrimary,
						OnPress: func() {
							store.ConfirmPairing(req.RequestID)
						},
					},
				},
			},
		},
	}
}

func (m Modal) renderQRSession(cx *core.Scope, sess *protocol.PairingSession, p theme.ChromePalette) core.Node {
	store := m.Store
	tr := store.Strings()

	return core.View{
		Style: core.Style{
			AlignItems: core.AlignCenter,
			Gap:        12,
		},
		Children: []core.Node{
			// Clean scannable QR card (soft off-white quiet frame)
			core.View{
				Style: core.Style{
					Padding:      core.All(8),
					CornerRadius: 16,
					BorderCurve:  core.BorderCurveContinuous,
					Background:   core.RGB(0xf8fafc),
					Shadows:      motion.CardShadows(p.Dark),
				},
				Children: []core.Node{
					QRView{
						Data:   sess.PairingURI,
						Size:   178,
						TestID: "pair-qr",
					},
				},
			},
			// Unified metadata block (Verification Code + LAN Server)
			core.View{
				Style: core.Style{
					Width:        core.Pct(100),
					CornerRadius: 10,
					BorderCurve:  core.BorderCurveContinuous,
					Background:   p.SurfaceBG,
					BorderWidth:  1,
					BorderColor:  p.Hairline,
					Overflow:     core.Hidden,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifySpaceBetween,
							Padding:        core.Symmetric(9, 12),
							Borders:        core.Edges{Bottom: 1},
							BorderColors:   core.EdgeColors{Bottom: p.Hairline},
						},
						Children: []core.Node{
							core.Text{
								Content: tr.VerificationCode,
								Style:   core.Style{FontSize: 11.5, Color: p.TextMuted},
							},
							core.Text{
								TestID:  "pair-session-code",
								Content: sess.Code,
								Style: core.Style{
									FontSize:      16,
									FontWeight:    ui.Semibold,
									FontFamily:    ui.Mono,
									LetterSpacing: 1.5,
									Color:         p.Text,
								},
							},
						},
					},
					core.View{
						Style: core.Style{
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifySpaceBetween,
							Padding:        core.Symmetric(8, 12),
							Gap:            8,
						},
						Children: []core.Node{
							core.Text{
								Content: tr.LANServerAddress,
								Style:   core.Style{FontSize: 11.5, Color: p.TextMuted, FlexShrink: core.NoShrink},
							},
							core.Text{
								TestID:   "pair-endpoint",
								Content:  sess.Endpoint,
								MaxLines: 1,
								Style:    core.Style{FontSize: 11, FontFamily: ui.Mono, Color: p.Text},
							},
						},
					},
				},
			},
			// Actions: Copy Link + Regenerate QR
			core.View{
				Style: core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter},
				Children: []core.Node{
					core.View{
						TestID: "pair-copy-link",
						Label:  tr.CopyLink,
						OnPress: func(core.PressEvent) {
							cx.SetClipboard(sess.PairingURI)
							store.Notify(tr.Copied)
						},
						Style: core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          6,
							Height:       core.Pt(30),
							Padding:      core.Symmetric(0, 12),
							CornerRadius: 7,
							Background:   p.SurfaceBG,
							BorderWidth:  1,
							BorderColor:  p.Border,
							Cursor:       core.CursorPointer,
							Hover:        &core.Style{Background: p.HoverBG},
						},
						Children: []core.Node{
							theme.Icon(lucide.Copy, 13, theme.Fixed(p.Text)),
							core.Text{Content: tr.CopyLink, Style: core.Style{FontSize: 12, FontWeight: ui.Medium, Color: p.Text}},
						},
					},
					core.View{
						TestID: "pair-regenerate",
						Label:  tr.RegenerateQR,
						OnPress: func(core.PressEvent) {
							store.OpenPairingSession()
						},
						Style: core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          6,
							Height:       core.Pt(30),
							Padding:      core.Symmetric(0, 12),
							CornerRadius: 7,
							Background:   p.SurfaceBG,
							BorderWidth:  1,
							BorderColor:  p.Border,
							Cursor:       core.CursorPointer,
							Hover:        &core.Style{Background: p.HoverBG},
						},
						Children: []core.Node{
							theme.Icon(lucide.RefreshCw, 13, theme.Fixed(p.Text)),
							core.Text{Content: tr.RegenerateQR, Style: core.Style{FontSize: 12, FontWeight: ui.Medium, Color: p.Text}},
						},
					},
				},
			},
			// Live pulsing radar status line
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					motion.PulseDot{Color: p.StatusWorking, Size: 7, Active: true},
					core.Text{
						Content: tr.WaitingForScan,
						Style:   core.Style{FontSize: 11.5, Color: p.TextMuted},
					},
				},
			},
		},
	}
}

func (m Modal) renderPairedDevices(status *protocol.PairingStatus, p theme.ChromePalette) core.Node {
	store := m.Store
	tr := store.Strings()
	var devices []protocol.PairedDevice
	if status != nil {
		devices = status.Devices
	}

	var rows []core.Node
	rows = append(rows, core.View{
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Padding:        core.Edges{Top: 12, Bottom: 4},
			Borders:        core.Edges{Top: 1},
			BorderColors:   core.EdgeColors{Top: p.Hairline},
		},
		Children: []core.Node{
			core.Text{
				Content: tr.PairedDevices,
				Style:   core.Style{FontSize: 12, FontWeight: ui.Semibold, Color: p.Text},
			},
			core.Text{
				Content: fmt.Sprintf("%d", len(devices)),
				Style:   core.Style{FontSize: 11, Color: p.TextFaint, FontVariant: core.FontTabularNums},
			},
		},
	})

	if len(devices) == 0 {
		rows = append(rows, core.View{
			Style: core.Style{Padding: core.Symmetric(10, 0), AlignItems: core.AlignCenter},
			Children: []core.Node{
				core.Text{
					Content: tr.NoPairedDevices,
					Style:   core.Style{FontSize: 12, Color: p.TextFaint},
				},
			},
		})
	} else {
		for _, dev := range devices {
			dev := dev
			devIcon := lucide.Laptop
			pl := strings.ToLower(dev.Platform)
			if strings.Contains(pl, "ios") || strings.Contains(pl, "android") || strings.Contains(pl, "mobile") {
				devIcon = lucide.Smartphone
			}
			subtitle := dev.PairedAt.Local().Format("Jan 2, 2006")
			if dev.Platform != "" {
				subtitle = dev.Platform + " · " + subtitle
			}
			rows = append(rows, core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(8, 10),
					CornerRadius:   8,
					Background:     p.SurfaceBG,
					BorderWidth:    1,
					BorderColor:    p.Hairline,
					Gap:            8,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, MinWidth: core.Pt(0)},
						Children: []core.Node{
							theme.Icon(devIcon, 15, theme.Fixed(p.Accent)),
							core.View{
								Style: core.Style{Gap: 1, FlexGrow: 1, MinWidth: core.Pt(0)},
								Children: []core.Node{
									core.Text{Content: dev.Name, MaxLines: 1, Style: core.Style{FontSize: 12, FontWeight: ui.Medium, Color: p.Text}},
									core.Text{Content: subtitle, MaxLines: 1, Style: core.Style{FontSize: 10, Color: p.TextFaint}},
								},
							},
						},
					},
					core.View{
						TestID: "pair-revoke-" + dev.DeviceID,
						Label:  tr.RevokeDevice,
						OnPress: func(core.PressEvent) {
							store.RevokePairedDevice(dev.DeviceID)
						},
						Style: core.Style{
							Height:         core.Pt(28),
							Padding:        core.Symmetric(0, 11),
							CornerRadius:   7,
							BorderCurve:    core.BorderCurveContinuous,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Background:     theme.WithAlpha(p.StatusError, 0.14),
							BorderWidth:    1,
							BorderColor:    theme.WithAlpha(p.StatusError, 0.36),
							Cursor:         core.CursorPointer,
							Transition:     motion.FastTransition,
							Hover:          &core.Style{Background: theme.WithAlpha(p.StatusError, 0.24)},
							Active:         motion.PressScale(),
						},
						Children: []core.Node{
							core.Text{
								Content: tr.RevokeDevice,
								Style:   core.Style{FontSize: 11.5, FontWeight: ui.Semibold, Color: p.StatusError},
							},
						},
					},
				},
			})
		}
	}

	return core.View{
		Style:    core.Style{Gap: 6},
		Children: rows,
	}
}
