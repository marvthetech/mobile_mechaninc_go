package main

// This file holds all the wording for the services. Each entry in services
// becomes a homepage card, a page at /services/{Slug}, and a form option.
//
// To add a service, also add its Code to the database type in a new migration
// (see migrations/003_service_categories.sql). Once requests have been saved
// with a Code, change the wording freely but never the Code itself.

type service struct {
	Code     string // Stored in the database and sent by the form.
	Slug     string // The page address: /services/{Slug}
	Name     string
	Detail   string // One sentence, for the card and the top of the page.
	Signs    []string
	Included []serviceItem
}

type serviceItem struct{ Name, Detail string }

var services = []service{
	{
		Code: "suspension_steering", Slug: "suspension-steering",
		Name:   "Suspension & Steering",
		Detail: "Repairs for a smoother ride, tighter steering, and quieter wheels.",
		Signs: []string{
			"Clunks or knocks over bumps",
			"The vehicle pulls to one side or wanders",
			"Loose, stiff, or shaky steering",
			"Uneven tire wear, or a hum that grows with speed",
		},
		Included: []serviceItem{
			{"Ride Control", "Shocks, struts, and complete quick-strut assemblies."},
			{"Chassis & Linkage", "Control arms, ball joints, sway bar links, and sway bar bushings."},
			{"Steering Components", "Inner and outer tie rod ends, idler and pitman arms, and steering rack prep."},
			{"Wheel End", "Press-in and bolt-on wheel bearings and hub assemblies."},
			{"Alignment Prep", "Suspension shake-downs and basic toe and camber adjustments."},
		},
	},
	{
		Code: "brake_service", Slug: "brakes",
		Name:   "Brakes & Hydraulic Systems",
		Detail: "Pads, rotors, calipers, hoses, and fluid service for confident stopping.",
		Signs: []string{
			"Squealing or grinding when you brake",
			"A soft, spongy, or sinking brake pedal",
			"Shaking or pulling while stopping",
			"A brake or ABS warning light",
		},
		Included: []serviceItem{
			{"Friction Wear Items", "Brake pads, rotors, brake shoes, and drums."},
			{"Hydraulic Components", "Brake calipers, wheel cylinders, and flexible brake hoses."},
			{"Parking Brake", "Parking brake cable adjustments and actuator replacements."},
			{"Fluid Service", "Brake fluid flushes, and manual or ABS scan-tool line bleeding."},
		},
	},
	{
		Code: "fluids_maintenance", Slug: "fluids-maintenance",
		Name:   "Fluid Flushes & Preventative Maintenance",
		Detail: "Cooling, drivetrain, and power steering service that helps prevent bigger repairs.",
		Signs: []string{
			"The temperature gauge runs high",
			"Puddles or drips under the vehicle",
			"Rough or delayed shifting",
			"A whine when you turn the steering wheel",
		},
		Included: []serviceItem{
			{"Cooling System", "Coolant exchanges, pressure testing, thermostats, radiator hoses, and accessory-driven water pumps."},
			{"Drivetrain Fluids", "Transmission pan drops and filter replacements, differential fluid changes, and transfer case services."},
			{"Power Steering", "Power steering fluid flushes, and pressure and return line replacements."},
		},
	},
	{
		Code: "starting_electrical", Slug: "starting-electrical",
		Name:   "Starting, Charging & Basic Electrical",
		Detail: "Help with no-starts, weak batteries, lights, and power accessories.",
		Signs: []string{
			"Slow cranking, clicking, or no start",
			"A battery or charging warning light",
			"Dim or flickering lights",
			"A window, blower fan, or light that stopped working",
		},
		Included: []serviceItem{
			{"Battery Service", "Load testing, terminal cleaning, battery replacement, and BMS scan-tool registration."},
			{"Starting & Charging", "Voltage drop testing, and starter and alternator replacements."},
			{"Circuit Protection & Switching", "Fuse diagnostics, relay testing and replacement, and minor ground or wiring repairs."},
			{"Lighting & Accessories", "Bulbs, headlight assemblies, blower motors, blower motor resistors, and window regulators and switches."},
		},
	},
	{
		Code: "tune_up", Slug: "tune-ups",
		Name:   "Tune-Ups & Engine Maintenance",
		Detail: "Ignition, filter, and belt service for smoother starts and everyday driving.",
		Signs: []string{
			"Rough idle, hesitation, or misfires",
			"Worse fuel economy than usual",
			"Squealing from the engine bay",
			"A scheduled tune-up is due or overdue",
		},
		Included: []serviceItem{
			{"Ignition", "Spark plugs, ignition coils, and spark plug wires, including upper intake plenum removal."},
			{"Air & Fuel Delivery", "Engine air filters, cabin air filters, PCV valves, accessible fuel filters, and throttle body and MAF cleaning with idle relearn."},
			{"Drive Belts", "Serpentine belts, belt tensioners, and idler pulleys."},
		},
	},
	{
		Code: "inspection_diagnostics", Slug: "inspections-diagnostics",
		Name:   "Inspections & Basic Diagnostics",
		Detail: "Used-car inspections, check engine light diagnosis, and leak and noise checks.",
		Signs: []string{
			"You are about to buy a used vehicle",
			"The check engine light is on",
			"You smell or see a fluid leak",
			"A new rattle or a louder exhaust",
		},
		Included: []serviceItem{
			{"Pre-Purchase Inspections (PPI)", "Multi-point evaluations of fluid leaks, suspension play, brake wear, tire tread, and battery health, plus full-module OBD-II scans."},
			{"Check Engine Light (CEL) Triage", "Fault code retrieval, freeze-frame review, and bolt-on sensor replacements such as O2, MAF, coolant temperature, and EVAP purge valves."},
			{"Leak & Noise Checks", "UV dye leak detection, and basic exhaust hanger and leak inspections."},
		},
	},
}

// Services no longer offered. Saved requests can still refer to them.
var retiredServices = map[string]string{
	"basic_engine_repair":     "Basic Engine Repair",
	"pre_purchase_inspection": "Pre-Purchase Inspections",
}

func hasService(code string) bool {
	for _, item := range services {
		if item.Code == code {
			return true
		}
	}
	return false
}

func serviceName(code string) string {
	for _, item := range services {
		if item.Code == code {
			return item.Name
		}
	}
	if name, ok := retiredServices[code]; ok {
		return name
	}
	return code
}

func serviceBySlug(slug string) *service {
	for i := range services {
		if services[i].Slug == slug {
			return &services[i]
		}
	}
	return nil
}
